package favicon

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/kit"
	"golang.org/x/net/html"
)

const Timeout = 4 * time.Second
const limit = 256 << 10

var direct = kit.DirectTransport()

type Icon []byte

func Read(r io.Reader) Icon {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(data) > limit {
		return nil
	}
	switch http.DetectContentType(data) {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/x-icon", "image/vnd.microsoft.icon":
		return data
	}
	return nil
}

func (i Icon) DataURL() string {
	if len(i) == 0 {
		return ""
	}
	return "data:" + http.DetectContentType(i) + ";base64," + base64.StdEncoding.EncodeToString(i)
}

// Fetch only visits the supplied origin unless the caller supplies its own URL policy.
func Fetch(ctx context.Context, base *url.URL, validate func(string) error) Icon {
	origin := &url.URL{Scheme: base.Scheme, Host: base.Host}
	allowed := func(target *url.URL) bool {
		if target.User != nil {
			return false
		}
		if validate == nil {
			return target.Scheme == origin.Scheme && strings.EqualFold(target.Host, origin.Host)
		}
		check := *target
		check.RawQuery, check.Fragment = "", ""
		return validate(check.String()) == nil
	}
	client := &http.Client{Transport: direct, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || !allowed(req.URL) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	get := func(target *url.URL) *http.Response {
		if !allowed(target) {
			return nil
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return nil
		}
		req.Header.Set("User-Agent", "aicat")
		res, err := client.Do(req)
		if err != nil {
			return nil
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			return nil
		}
		return res
	}
	iconData := func(target *url.URL) Icon {
		res := get(target)
		if res == nil {
			return nil
		}
		defer res.Body.Close()
		return Read(res.Body)
	}
	if data := iconData(origin.ResolveReference(&url.URL{Path: "/favicon.ico"})); data != nil {
		return data
	}
	res := get(origin)
	if res == nil {
		return nil
	}
	defer res.Body.Close()
	for _, candidate := range iconLinks(res) {
		if data := iconData(candidate); data != nil {
			return data
		}
	}
	return nil
}

func iconLinks(res *http.Response) []*url.URL {
	z := html.NewTokenizer(io.LimitReader(res.Body, limit))
	var candidates []*url.URL
	for len(candidates) < 6 {
		t := z.Next()
		if t == html.ErrorToken {
			break
		}
		if t != html.StartTagToken && t != html.SelfClosingTagToken {
			continue
		}
		token := z.Token()
		if token.Data != "link" {
			continue
		}
		var rel, href string
		for _, a := range token.Attr {
			if a.Key == "rel" {
				rel = strings.ToLower(a.Val)
			} else if a.Key == "href" {
				href = a.Val
			}
		}
		if href != "" && slices.ContainsFunc(strings.Fields(rel), func(v string) bool { return v == "icon" || v == "apple-touch-icon" }) {
			if ref, err := url.Parse(href); err == nil {
				candidates = append(candidates, res.Request.URL.ResolveReference(ref))
			}
		}
	}
	return candidates
}
