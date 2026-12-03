package collie

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"unicode"
)

type replyFile struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Machine  string `json:"machine"` // empty identifies the hub
	Fallback bool   `json:"fallback,omitempty"`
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

func (s *Server) replyOrigin(r *http.Request) string {
	_, device := s.identity(r)
	if device != nil && device.Kind == "machine" {
		return device.ID
	}
	return ""
}

func (s *Server) replyFiles(origin string, paths []string) ([]replyFile, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	files := make([]replyFile, 0, len(paths))
	for i, raw := range paths {
		machine, file, err := splitReplyFile(raw)
		if err != nil {
			return nil, fmt.Errorf("--file %d: %w", i+1, err)
		}
		fallback := machine == ""
		switch strings.ToLower(machine) {
		case "":
			machine = origin
		case "hub", "local":
			machine = ""
		default:
			if s.herdr == nil {
				return nil, fmt.Errorf("--file %d: unknown machine", i+1)
			}
			machines := s.herdr.Machines()
			idx := slices.IndexFunc(machines, func(m Machine) bool { return strings.EqualFold(m.ID, machine) })
			if idx < 0 {
				idx = slices.IndexFunc(machines, func(m Machine) bool { return strings.EqualFold(m.Name, machine) })
			}
			if idx < 0 {
				return nil, fmt.Errorf("--file %d: unknown machine", i+1)
			}
			machine = machines[idx].ID
		}
		// Remote references can be created while the node is offline. The
		// authenticated reader checks the target when the viewer opens it.
		if machine == "" {
			info, err := os.Stat(file)
			missingWithNodes := fallback && os.IsNotExist(err) && s.herdr != nil &&
				slices.ContainsFunc(s.herdr.Machines(), func(m Machine) bool { return !m.Local && m.Online })
			if !missingWithNodes && (err != nil || !info.Mode().IsRegular()) {
				return nil, fmt.Errorf("--file %d: expected an existing regular file", i+1)
			}
		}
		files = append(files, replyFile{Name: path.Base(file), Path: file, Machine: machine, Fallback: fallback})
	}
	return files, nil
}
