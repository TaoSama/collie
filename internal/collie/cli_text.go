package collie

import (
	"flag"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const cliTextUsage = "Use <<'EOF' for text with backticks or $. Avoid wrapping it in double quotes. Use - to explicitly read stdin."

func cliTextFlags(fs *flag.FlagSet, command string) *bool {
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: collie %s [flags] [text | -]\n\ncollie %s <<'EOF'\nYour message\nEOF\n\n%s\n\n", command, command, cliTextUsage)
		fs.PrintDefaults()
	}
	return fs.Bool("force", false, "send positional text even if it contains a shell diagnostic")
}

// Match shell diagnostics, including the local command-not-found handler's
// output, embedded in text. Bare phrases like "command not found" are prose.
const shellCommand = `[-./\w\pL\pN]+`

var shellDiagnostic = regexp.MustCompile(`未找到命令：[ \t]*` + shellCommand +
	`|\bbash: (?:line [0-9]+: )?` + shellCommand + `: command not found\b` +
	`|\bzsh:(?:[0-9]+:)? (?:(?:command not found|no such file or directory): ` + shellCommand +
	`|` + shellCommand + `: (?:command not found|no such file or directory)\b)`)

// textArg joins body words or reads stdin when given "-" or no body on a pipe.
func textArg(args []string, in io.Reader, tty, checkArg bool) (string, error) {
	t := strings.Join(args, " ")
	fromStdin := in != nil && (t == "-" || (t == "" && !tty))
	if fromStdin {
		b, err := io.ReadAll(in)
		if err != nil {
			return "", err
		}
		t = string(b)
	}
	if strings.TrimSpace(t) == "" {
		return "", fmt.Errorf("text is required")
	}
	if checkArg && !fromStdin && shellDiagnostic.MatchString(t) {
		return "", fmt.Errorf("text contains a shell diagnostic, possibly from command substitution before Collie started. Resend the original via <<'EOF' or use --force if the text is intentional")
	}
	return t, nil
}
