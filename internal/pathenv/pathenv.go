package pathenv

import (
	"fmt"
	"os"
	"path"
	"strings"
	"unicode"
)

func Join(root, relative string) (string, error) {
	if !ValidRoot(root) {
		return "", fmt.Errorf("location root must be absolute or environment-based: %q", root)
	}
	if relative == "" || strings.Contains(relative, "\x00") {
		return "", fmt.Errorf("transfer path is empty or contains NUL")
	}
	for _, part := range strings.Split(relative, "/") {
		if part == ".." {
			return "", fmt.Errorf("transfer path escapes location root: %q", relative)
		}
	}
	return path.Join(root, strings.TrimLeft(relative, "/")), nil
}

// ValidRoot reports whether root is an absolute path or an environment-root
// expression such as $PROJECT or ${PROJECT}/scratch.
func ValidRoot(root string) bool {
	if strings.HasPrefix(root, "/") {
		return true
	}
	_, rest, ok := variable(root)
	return ok && (rest == "" || strings.HasPrefix(rest, "/"))
}

// Expand resolves environment variables in a configured remote path. Missing
// variables are errors so a typo cannot turn a transfer into the wrong path.
func Expand(value string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(value); {
		if value[i] != '$' {
			out.WriteByte(value[i])
			i++
			continue
		}
		name, rest, ok := variable(value[i:])
		if !ok {
			return "", fmt.Errorf("invalid environment variable expression near %q", value[i:])
		}
		resolved, exists := os.LookupEnv(name)
		if !exists || resolved == "" {
			return "", fmt.Errorf("environment variable %s is unset or empty", name)
		}
		if strings.IndexByte(resolved, 0) >= 0 {
			return "", fmt.Errorf("environment variable %s contains NUL", name)
		}
		out.WriteString(resolved)
		i += len(value[i:]) - len(rest)
	}
	return out.String(), nil
}

func variable(value string) (name, rest string, ok bool) {
	if !strings.HasPrefix(value, "$") {
		return "", value, false
	}
	if strings.HasPrefix(value, "${") {
		end := strings.IndexByte(value[2:], '}')
		if end <= 0 {
			return "", value, false
		}
		end += 2
		name = value[2:end]
		if !validName(name) {
			return "", value, false
		}
		return name, value[end+1:], true
	}
	i := 1
	for i < len(value) && (value[i] == '_' || unicode.IsLetter(rune(value[i])) || (i > 1 && unicode.IsDigit(rune(value[i])))) {
		i++
	}
	if i == 1 {
		return "", value, false
	}
	return value[1:i], value[i:], true
}

func validName(name string) bool {
	if name == "" || !(name[0] == '_' || unicode.IsLetter(rune(name[0]))) {
		return false
	}
	for _, r := range name[1:] {
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}
