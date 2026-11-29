package collie

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	marketAPI = "https://api.github.com"
	marketRaw = "https://raw.githubusercontent.com"
	marketWeb = "https://github.com"
)

func marketRepoPath(repo string) string {
	owner, name, _ := strings.Cut(marketRepoName(repo), "/")
	return url.PathEscape(owner) + "/" + url.PathEscape(name)
}

func marketGET(ctx context.Context, endpoint, accept, token string, maxBytes int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, marketWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, marketHTTPError(resp, token == "")
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err == nil && int64(len(b)) > maxBytes {
		err = fmt.Errorf("超过 %d 字节", maxBytes)
	}
	return b, err
}

func marketHTTPError(resp *http.Response, anonymous bool) error {
	switch resp.StatusCode {
	case http.StatusForbidden, http.StatusTooManyRequests:
		if anonymous && resp.Header.Get("X-RateLimit-Remaining") == "0" {
			reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64)
			if err == nil && reset > 0 {
				return fmt.Errorf("GitHub 匿名额度用完，约 %s 恢复（hub 时间）", time.Unix(reset, 0).Format("15:04"))
			}
			return fmt.Errorf("GitHub 匿名额度用完，请稍后重试")
		}
	case http.StatusNotFound, http.StatusUnauthorized:
		return fmt.Errorf("%s（私有仓库要填 token）", resp.Status)
	}
	return fmt.Errorf("%s", resp.Status)
}
