//go:build vosk

package asr

/*
#cgo CFLAGS: -O2
#include <windows.h>
#include <stdlib.h>

#ifndef LOAD_LIBRARY_SEARCH_DEFAULT_DIRS
#define LOAD_LIBRARY_SEARCH_DEFAULT_DIRS 0x00001000
#endif
#ifndef LOAD_LIBRARY_SEARCH_USER_DIRS
#define LOAD_LIBRARY_SEARCH_USER_DIRS 0x00000400
#endif

typedef struct VoskModel VoskModel;
typedef struct VoskRecognizer VoskRecognizer;

typedef VoskModel *(*pfn_model_new)(const char *);
typedef void (*pfn_model_free)(VoskModel *);
typedef VoskRecognizer *(*pfn_rec_new)(VoskModel *, float);
typedef void (*pfn_rec_free)(VoskRecognizer *);
typedef int (*pfn_accept)(VoskRecognizer *, const char *, int);
typedef const char *(*pfn_result)(VoskRecognizer *);
typedef void (*pfn_log)(int);

static HMODULE amc_dll;
static pfn_model_new amc_model_new_fn;
static pfn_model_free amc_model_free_fn;
static pfn_rec_new amc_rec_new_fn;
static pfn_rec_free amc_rec_free_fn;
static pfn_accept amc_accept_fn;
static pfn_result amc_result_fn;
static pfn_result amc_final_fn;
static pfn_log amc_log_fn;

// amc_vosk_load 在运行时加载 libvosk.dll，避免 exe 静态导入该 DLL。
static int amc_vosk_load(const wchar_t *dir, const wchar_t *dll) {
	if (amc_dll != NULL) {
		return 0;
	}
	if (dir != NULL) {
		AddDllDirectory(dir);
	}
	amc_dll = LoadLibraryExW(dll, NULL,
		LOAD_LIBRARY_SEARCH_DEFAULT_DIRS | LOAD_LIBRARY_SEARCH_USER_DIRS);
	if (amc_dll == NULL) {
		return (int)GetLastError();
	}
	amc_model_new_fn = (pfn_model_new)GetProcAddress(amc_dll, "vosk_model_new");
	amc_model_free_fn = (pfn_model_free)GetProcAddress(amc_dll, "vosk_model_free");
	amc_rec_new_fn = (pfn_rec_new)GetProcAddress(amc_dll, "vosk_recognizer_new");
	amc_rec_free_fn = (pfn_rec_free)GetProcAddress(amc_dll, "vosk_recognizer_free");
	amc_accept_fn = (pfn_accept)GetProcAddress(amc_dll, "vosk_recognizer_accept_waveform");
	amc_result_fn = (pfn_result)GetProcAddress(amc_dll, "vosk_recognizer_result");
	amc_final_fn = (pfn_result)GetProcAddress(amc_dll, "vosk_recognizer_final_result");
	amc_log_fn = (pfn_log)GetProcAddress(amc_dll, "vosk_set_log_level");
	if (amc_model_new_fn == NULL || amc_model_free_fn == NULL ||
		amc_rec_new_fn == NULL || amc_rec_free_fn == NULL ||
		amc_accept_fn == NULL || amc_result_fn == NULL ||
		amc_final_fn == NULL || amc_log_fn == NULL) {
		return -1;
	}
	return 0;
}

static void *amc_model_new(const char *path) {
	if (amc_model_new_fn == NULL) {
		return NULL;
	}
	return (void *)amc_model_new_fn(path);
}

static void amc_model_free(void *model) {
	if (amc_model_free_fn != NULL && model != NULL) {
		amc_model_free_fn((VoskModel *)model);
	}
}

static void *amc_rec_new(void *model, float rate) {
	if (amc_rec_new_fn == NULL || model == NULL) {
		return NULL;
	}
	return (void *)amc_rec_new_fn((VoskModel *)model, rate);
}

static void amc_rec_free(void *rec) {
	if (amc_rec_free_fn != NULL && rec != NULL) {
		amc_rec_free_fn((VoskRecognizer *)rec);
	}
}

static int amc_rec_accept(void *rec, const char *data, int len) {
	if (amc_accept_fn == NULL || rec == NULL) {
		return 0;
	}
	return amc_accept_fn((VoskRecognizer *)rec, data, len);
}

static const char *amc_rec_result(void *rec) {
	if (amc_result_fn == NULL || rec == NULL) {
		return "";
	}
	return amc_result_fn((VoskRecognizer *)rec);
}

static const char *amc_rec_final(void *rec) {
	if (amc_final_fn == NULL || rec == NULL) {
		return "";
	}
	return amc_final_fn((VoskRecognizer *)rec);
}

static void amc_set_log_level(int level) {
	if (amc_log_fn != NULL) {
		amc_log_fn(level);
	}
}
*/
import "C"

import (
	"fmt"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"amc/internal/assets"
)

// VoskModel 是 Vosk 模型句柄。
type VoskModel struct{ ptr unsafe.Pointer }

// VoskRecognizer 是 Vosk 识别器句柄。
type VoskRecognizer struct{ ptr unsafe.Pointer }

var (
	loadOnce sync.Once
	loadErr  error
)

// loadVosk 定位并加载 Vosk 运行时（内嵌构建会先释放 DLL）。
func loadVosk() error {
	loadOnce.Do(func() {
		dir, err := assets.VoskRuntimeDir()
		if err != nil {
			loadErr = err
			return
		}
		dirPtr, err := windows.UTF16PtrFromString(dir)
		if err != nil {
			loadErr = err
			return
		}
		dllPtr, err := windows.UTF16PtrFromString(filepath.Join(dir, assets.VoskDLLName))
		if err != nil {
			loadErr = err
			return
		}
		code := int(C.amc_vosk_load(
			(*C.wchar_t)(unsafe.Pointer(dirPtr)),
			(*C.wchar_t)(unsafe.Pointer(dllPtr)),
		))
		if code != 0 {
			loadErr = fmt.Errorf(
				"加载 Vosk 运行时失败（%d / 0x%X）：请确认 %s 与其依赖 DLL 完整",
				code, uint32(code), dir)
		}
	})
	return loadErr
}

// PreloadRuntime 预加载 Vosk 运行时：释放内嵌 DLL 并完成 LoadLibrary。
func PreloadRuntime() error {
	return loadVosk()
}

// SetLogLevel 设置 Vosk 日志等级；-1 表示静默。
func SetLogLevel(level int) {
	if loadVosk() == nil {
		C.amc_set_log_level(C.int(level))
	}
}

// NewModel 加载模型目录。
func NewModel(path string) (*VoskModel, error) {
	if err := loadVosk(); err != nil {
		return nil, err
	}
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	ptr := C.amc_model_new(cpath)
	if ptr == nil {
		return nil, fmt.Errorf("加载 Vosk 模型失败：%s", path)
	}
	return &VoskModel{ptr: ptr}, nil
}

// Free 释放模型。
func (m *VoskModel) Free() {
	if m == nil || m.ptr == nil {
		return
	}
	C.amc_model_free(m.ptr)
	m.ptr = nil
}

// NewRecognizer 创建识别器。
func (m *VoskModel) NewRecognizer(rate float32) (*VoskRecognizer, error) {
	if err := loadVosk(); err != nil {
		return nil, err
	}
	if m == nil || m.ptr == nil {
		return nil, fmt.Errorf("模型已释放")
	}
	ptr := C.amc_rec_new(m.ptr, C.float(rate))
	if ptr == nil {
		return nil, fmt.Errorf("创建识别器失败")
	}
	return &VoskRecognizer{ptr: ptr}, nil
}

// AcceptWaveform 送入 16-bit PCM，返回 1 表示有完整结果。
func (r *VoskRecognizer) AcceptWaveform(pcm []byte) int {
	if r == nil || r.ptr == nil || len(pcm) == 0 {
		return 0
	}
	return int(C.amc_rec_accept(r.ptr, (*C.char)(unsafe.Pointer(&pcm[0])), C.int(len(pcm))))
}

// Result 返回最近一次完整结果的 JSON。
func (r *VoskRecognizer) Result() string {
	if r == nil || r.ptr == nil {
		return ""
	}
	return C.GoString(C.amc_rec_result(r.ptr))
}

// FinalResult 返回最后一段结果的 JSON。
func (r *VoskRecognizer) FinalResult() string {
	if r == nil || r.ptr == nil {
		return ""
	}
	return C.GoString(C.amc_rec_final(r.ptr))
}

// Free 释放识别器。
func (r *VoskRecognizer) Free() {
	if r == nil || r.ptr == nil {
		return
	}
	C.amc_rec_free(r.ptr)
	r.ptr = nil
}
