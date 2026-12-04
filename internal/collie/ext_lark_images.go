package collie

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

const (
	capSendImages      = "send_images"
	larkImageMost      = 10 << 20
	larkImageBatchMost = 20 << 20
)

func larkImageReply(thread, to string, files int) bool {
	ext, _, ok := channelOf(thread)
	return files > 0 && (to == larkxID || (to == "" && ok && ext == larkxID))
}

var errLarkOtherFiles = errors.New("飞书扩展目前支持文字和图片，暂不支持发送其他文件")

// validateLarkImages runs before the outbox takes ownership of staged uploads.
// The detected MIME is authoritative, including when the browser resized or
// converted the original file before uploading it.
func (h *extHost) validateLarkImages(files []sendFile) error {
	var total int64
	for i := range files {
		f := &files[i]
		head, size, err := h.larkImageHeader(*f)
		if err != nil {
			return err
		}
		mime := http.DetectContentType(head)
		switch mime {
		case "image/png", "image/jpeg", "image/gif", "image/webp":
		default:
			if strings.HasPrefix(mime, "image/") || strings.HasPrefix(f.Mime, "image/") {
				return fmt.Errorf("飞书仅支持 PNG、JPEG、GIF 和 WebP 图片，或图片内容已损坏")
			}
			return errLarkOtherFiles
		}
		if size > larkImageMost {
			return fmt.Errorf("单张飞书图片不能超过 %d MiB", larkImageMost>>20)
		}
		total += size
		if total > larkImageBatchMost {
			return fmt.Errorf("一次发送的飞书图片合计不能超过 %d MiB", larkImageBatchMost>>20)
		}
		f.Mime = mime
	}
	return nil
}

func (h *extHost) larkImageHeader(f sendFile) ([]byte, int64, error) {
	if f.ID == "" {
		b, err := base64.StdEncoding.DecodeString(f.Data)
		return b[:min(len(b), 512)], int64(len(b)), err
	}
	path, ok := h.stagedPath(f.ID)
	if !ok {
		return nil, 0, fmt.Errorf("附件不可用：%s", uploadName(f.Name))
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	header, readErr := io.ReadAll(io.LimitReader(file, 512))
	info, statErr := file.Stat()
	if err := errors.Join(readErr, statErr, file.Close()); err != nil {
		return nil, 0, err
	}
	return header, info.Size(), nil
}
