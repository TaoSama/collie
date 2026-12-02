package collie

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"strings"
	"unicode"
)

type replyFile struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Machine string `json:"machine"` // empty pins the reader to the hub
}

func isReplyFileThread(thread string) bool {
	return thread == "" || strings.HasPrefix(thread, "chat:") && len(thread) > len("chat:")
}

// The reader takes a Unix path and a separate machine ID. Clean the spelling
// without dereferencing symlinks, so paths through a symlinked home still work.
func splitReplyFile(raw string) (machine, file string, err error) {
	if strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return "", "", fmt.Errorf("file path contains a control character")
	}
	file = strings.TrimSpace(raw)
	if !strings.HasPrefix(file, "/") {
		var ok bool
		machine, file, ok = strings.Cut(file, ":")
		if !ok || machine == "" || strings.ContainsAny(machine, "/\\") || strings.TrimSpace(machine) != machine {
			return "", "", fmt.Errorf("use /absolute/path or machine:/absolute/path")
		}
	}
	if !strings.HasPrefix(file, "/") || strings.HasSuffix(file, "/") || path.Clean(file) == "/" {
		return "", "", fmt.Errorf("expected an absolute file path")
	}
	return machine, path.Clean(file), nil
}

func isRegularReplyFile(file string) bool {
	info, err := os.Stat(file)
	return err == nil && info.Mode().IsRegular()
}

func (s *Server) replyFiles(r *http.Request, paths []string) ([]replyFile, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	_, device := s.identity(r)
	var origin string
	if device != nil && device.Kind == "machine" {
		origin = device.ID
	}
	files := make([]replyFile, 0, len(paths))
	for i, raw := range paths {
		machine, file, err := splitReplyFile(raw)
		if err != nil {
			return nil, fmt.Errorf("--file %d: %w", i+1, err)
		}
		switch machine {
		case "":
			machine = origin
		case "hub", "local":
			machine = ""
		default:
			known := false
			if s.herdr != nil {
				for _, m := range s.herdr.Machines() {
					if m.ID == machine || strings.EqualFold(m.Name, machine) {
						machine, known = m.ID, true
						break
					}
				}
			}
			if !known {
				return nil, fmt.Errorf("--file %d: unknown machine", i+1)
			}
		}
		// Remote references can be created while the node is offline. The
		// authenticated reader checks the target when the viewer opens it.
		if machine == "" && origin == "" && !isRegularReplyFile(file) {
			return nil, fmt.Errorf("--file %d: expected an existing regular file", i+1)
		}
		files = append(files, replyFile{Name: path.Base(file), Path: file, Machine: machine})
	}
	return files, nil
}
