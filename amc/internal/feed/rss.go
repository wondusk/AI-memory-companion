package feed

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"
)

// rssFetcher 解析 RSS 2.0 / RSS 1.0(RDF) / Atom。
type rssFetcher struct{}

func (rssFetcher) Kind() string { return KindRSS }

func (rssFetcher) Fetch(ctx context.Context, f *Feed, since time.Time) ([]Fetched, *Cursor, error) {
	var cur *Cursor
	if f.ETag != "" || f.LastModified != "" {
		cur = &Cursor{ETag: f.ETag, LastModified: f.LastModified}
	}
	raw, next, notModified, err := fetchRaw(ctx, f.URL, cur)
	if err != nil {
		return nil, nil, err
	}
	if notModified {
		return nil, next, nil
	}
	items, err := ParseFeedXML(raw)
	if err != nil {
		return nil, next, err
	}
	if !since.IsZero() {
		filtered := items[:0]
		for _, it := range items {
			if it.PublishedAt.IsZero() || !it.PublishedAt.Before(since) {
				filtered = append(filtered, it)
			}
		}
		items = filtered
	}
	return items, next, nil
}

type rssDoc struct {
	XMLName xml.Name
	Channel struct {
		Title string `xml:"title"`
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
			Content     string `xml:"encoded"`
			GUID        string `xml:"guid"`
			PubDate     string `xml:"pubDate"`
			Date        string `xml:"date"`
			Creator     string `xml:"creator"`
			Author      string `xml:"author"`
		} `xml:"item"`
	} `xml:"channel"`
	Entries []struct {
		Title     string `xml:"title"`
		Summary   string `xml:"summary"`
		Content   string `xml:"content"`
		ID        string `xml:"id"`
		Updated   string `xml:"updated"`
		Published string `xml:"published"`
		Author    struct {
			Name string `xml:"name"`
		} `xml:"author"`
		Link []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
		} `xml:"link"`
	} `xml:"entry"`
	// RSS 1.0 (RDF) 的条目直接挂在根下。
	RDFItems []struct {
		Title       string `xml:"title"`
		Link        string `xml:"link"`
		Description string `xml:"description"`
		Content     string `xml:"encoded"`
		About       string `xml:"about,attr"`
		Date        string `xml:"date"`
		Creator     string `xml:"creator"`
	} `xml:"item"`
}

// ParseFeedXML 从原始 XML 中抽取条目，兼容 RSS 2.0 / RSS 1.0 / Atom。
func ParseFeedXML(raw []byte) ([]Fetched, error) {
	if looksLikeHTML(raw) {
		return nil, fmt.Errorf("该地址返回的是网页而不是 RSS/Atom（平台可能不提供订阅源，需要借助 RSSHub 之类中转）")
	}
	var doc rssDoc
	if err := xml.Unmarshal(raw, &doc); err != nil {
		// 部分源带不合规实体，退化为宽松解析一次。
		cleaned := stripInvalidXML([]byte(raw))
		if err2 := xml.Unmarshal(cleaned, &doc); err2 != nil {
			return nil, fmt.Errorf("源内容不是可解析的 RSS/Atom：%w", err)
		}
	}

	var out []Fetched
	for _, it := range doc.Channel.Items {
		out = append(out, Fetched{
			ExternalID:  firstNonEmpty(it.GUID, it.Link, it.Title),
			URL:         strings.TrimSpace(it.Link),
			Author:      firstNonEmpty(it.Creator, it.Author),
			Title:       cleanText(it.Title),
			Body:        cleanText(firstNonEmpty(it.Content, it.Description)),
			PublishedAt: parseTime(firstNonEmpty(it.PubDate, it.Date)),
		})
	}
	for _, it := range doc.RDFItems {
		out = append(out, Fetched{
			ExternalID:  firstNonEmpty(it.About, it.Link, it.Title),
			URL:         strings.TrimSpace(it.Link),
			Author:      it.Creator,
			Title:       cleanText(it.Title),
			Body:        cleanText(firstNonEmpty(it.Content, it.Description)),
			PublishedAt: parseTime(it.Date),
		})
	}
	for _, e := range doc.Entries {
		link := ""
		for _, l := range e.Link {
			if l.Rel == "" || l.Rel == "alternate" {
				link = l.Href
				break
			}
		}
		out = append(out, Fetched{
			ExternalID:  firstNonEmpty(e.ID, link, e.Title),
			URL:         strings.TrimSpace(link),
			Author:      e.Author.Name,
			Title:       cleanText(e.Title),
			Body:        cleanText(firstNonEmpty(e.Content, e.Summary)),
			PublishedAt: parseTime(firstNonEmpty(e.Published, e.Updated)),
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("源里没有找到任何条目（可能不是 RSS/Atom 地址）")
	}
	return out, nil
}

var (
	tagRe     = regexp.MustCompile(`(?s)<[^>]*>`)
	scriptRe  = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	invalidRe = regexp.MustCompile(`[\x00-\x08\x0B\x0C\x0E-\x1F]`)
)

// cleanText 去标签、解实体、折叠空白。
func cleanText(s string) string {
	s = scriptRe.ReplaceAllString(s, " ")
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	return strings.Join(strings.Fields(s), " ")
}

// looksLikeHTML 识别「平台页面被当成订阅源」这种最常见的配置错误。
func looksLikeHTML(raw []byte) bool {
	head := strings.ToLower(strings.TrimSpace(string(raw[:min(len(raw), 512)])))
	return strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func stripInvalidXML(b []byte) []byte {
	return invalidRe.ReplaceAll(b, nil)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

var timeLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	time.RFC1123Z,
	time.RFC1123,
	time.RFC822Z,
	time.RFC822,
	"Mon, 2 Jan 2006 15:04:05 -0700",
	"Mon, 2 Jan 2006 15:04:05 MST",
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02 15:04:05",
	"2006-01-02",
}

func parseTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// FetchFeedTitle 读取订阅源自身的标题（channel/feed 的 title），
// 用于把「B站 UP 2267573」这种地址名换成真实 UP 主名。
func FetchFeedTitle(ctx context.Context, url string) string {
	raw, _, _, err := fetchRaw(ctx, url, nil)
	if err != nil {
		return ""
	}
	var doc struct {
		XMLName xml.Name
		Channel struct {
			Title string `xml:"title"`
		} `xml:"channel"`
		Title string `xml:"title"`
	}
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return ""
	}
	if t := strings.TrimSpace(doc.Channel.Title); t != "" {
		return cleanText(t)
	}
	return cleanText(strings.TrimSpace(doc.Title))
}
