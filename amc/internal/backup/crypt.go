// Package backup 的口令加密层：把备份 zip 流式加密成 .amcbackup。
//
// 文件格式（小端整数）：
//
//	magic   [7]byte  "AMCBK1" + 版本号 1
//	salt    [16]byte Argon2id 盐
//	nonce   [12]byte AES-GCM 基础 nonce（末 4 字节为块计数器）
//	chunk   uint32   明文块大小
//	loop    uint32 密文长度 + 密文（AAD 为块序号），长度 0 表示结束
//
// 分块是为了避免把整库读进内存；每块独立认证，篡改任意一块都会解密失败。
package backup

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	encMagic      = "AMCBK1\x01"
	encSaltLen    = 16
	encNonceLen   = 12
	encChunkSize  = 64 << 10
	encHeaderLen  = len(encMagic) + encSaltLen + encNonceLen + 4
	argonTime     = 3
	argonMemory   = 64 * 1024 // KiB → 64 MiB
	argonThreads  = 4
	argonKeyBytes = 32
)

// EncryptedExt 是加密备份的扩展名。
const EncryptedExt = ".amcbackup"

// ErrNeedPassword 表示备份已加密但没有提供口令。
var ErrNeedPassword = errors.New("这个备份已加密，请填写备份口令")

// ErrBadPassword 表示口令错误或文件被篡改。
var ErrBadPassword = errors.New("备份口令错误，或文件已损坏")

func deriveKey(passphrase string, salt []byte) []byte {
	return argon2.IDKey([]byte(passphrase), salt, argonTime, argonMemory, argonThreads, argonKeyBytes)
}

// IsEncryptedFile 判断一个备份文件是否为本包生成的加密格式。
func IsEncryptedFile(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	head := make([]byte, len(encMagic))
	if _, err := io.ReadFull(f, head); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return false, nil
		}
		return false, err
	}
	return string(head) == encMagic, nil
}

// EncryptFile 把 src（通常是 zip）加密写入 dst，返回写入字节数。
func EncryptFile(src, dst, passphrase string) (int64, error) {
	if strings.TrimSpace(passphrase) == "" {
		return 0, errors.New("备份口令不能为空")
	}
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	out, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	written, encErr := encryptStream(in, out, passphrase)
	closeErr := out.Close()
	if encErr != nil {
		_ = os.Remove(dst)
		return 0, encErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return 0, closeErr
	}
	return written, nil
}

// DecryptFile 把加密备份解密到 dst（通常是一个临时 zip）。
func DecryptFile(src, dst, passphrase string) error {
	if strings.TrimSpace(passphrase) == "" {
		return ErrNeedPassword
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	decErr := decryptStream(in, out, passphrase)
	closeErr := out.Close()
	if decErr != nil {
		_ = os.Remove(dst)
		return decErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	return nil
}

func encryptStream(in io.Reader, out io.Writer, passphrase string) (int64, error) {
	salt := make([]byte, encSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return 0, err
	}
	nonce := make([]byte, encNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return 0, err
	}
	block, err := aes.NewCipher(deriveKey(passphrase, salt))
	if err != nil {
		return 0, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return 0, err
	}

	cw := &countWriter{w: out}
	bw := bufio.NewWriterSize(cw, 1<<16)
	if _, err := bw.WriteString(encMagic); err != nil {
		return 0, err
	}
	if _, err := bw.Write(salt); err != nil {
		return 0, err
	}
	if _, err := bw.Write(nonce); err != nil {
		return 0, err
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], encChunkSize)
	if _, err := bw.Write(size[:]); err != nil {
		return 0, err
	}

	plain := make([]byte, encChunkSize)
	var counter uint32
	for {
		n, readErr := io.ReadFull(in, plain)
		if readErr == io.EOF {
			break
		}
		if readErr == io.ErrUnexpectedEOF {
			readErr = nil
		}
		if readErr != nil {
			return 0, readErr
		}
		aad := counterAAD(counter)
		sealed := gcm.Seal(nil, blockNonce(nonce, counter), plain[:n], aad)
		binary.BigEndian.PutUint32(size[:], uint32(len(sealed)))
		if _, err := bw.Write(size[:]); err != nil {
			return 0, err
		}
		if _, err := bw.Write(sealed); err != nil {
			return 0, err
		}
		counter++
	}

	binary.BigEndian.PutUint32(size[:], 0)
	if _, err := bw.Write(size[:]); err != nil {
		return 0, err
	}
	if err := bw.Flush(); err != nil {
		return 0, err
	}
	return cw.n, nil
}

// countWriter 统计实际写出的字节数，避免依赖 out 是否为 *os.File。
type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func decryptStream(in io.Reader, out io.Writer, passphrase string) error {
	br := bufio.NewReaderSize(in, 1<<16)
	head := make([]byte, encHeaderLen)
	if _, err := io.ReadFull(br, head); err != nil {
		return fmt.Errorf("备份文件头不完整：%w", err)
	}
	if string(head[:len(encMagic)]) != encMagic {
		return errors.New("不是有效的加密备份文件")
	}
	off := len(encMagic)
	salt := head[off : off+encSaltLen]
	off += encSaltLen
	nonce := head[off : off+encNonceLen]
	off += encNonceLen
	chunk := binary.BigEndian.Uint32(head[off : off+4])
	if chunk == 0 || chunk > 16<<20 {
		return errors.New("备份文件块大小异常")
	}
	block, err := aes.NewCipher(deriveKey(passphrase, salt))
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}

	var counter uint32
	buf := make([]byte, chunk+uint32(gcm.Overhead()))
	var lenBuf [4]byte
	for {
		if _, err := io.ReadFull(br, lenBuf[:]); err != nil {
			if err == io.EOF {
				return errors.New("备份文件被截断")
			}
			return err
		}
		n := binary.BigEndian.Uint32(lenBuf[:])
		if n == 0 {
			return nil
		}
		if n > chunk+uint32(gcm.Overhead()) {
			return errors.New("备份文件块长度异常")
		}
		if _, err := io.ReadFull(br, buf[:n]); err != nil {
			return errors.New("备份文件被截断")
		}
		plain, err := gcm.Open(nil, blockNonce(nonce, counter), buf[:n], counterAAD(counter))
		if err != nil {
			return ErrBadPassword
		}
		if _, err := out.Write(plain); err != nil {
			return err
		}
		counter++
	}
}

func blockNonce(base []byte, counter uint32) []byte {
	out := make([]byte, len(base))
	copy(out, base)
	binary.BigEndian.PutUint32(out[len(out)-4:], binary.BigEndian.Uint32(base[len(base)-4:])+counter)
	return out
}

func counterAAD(counter uint32) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], counter)
	return b[:]
}
