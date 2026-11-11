package install

import "fmt"

// Platform maps uname output to release artifact names.
func Platform(unameS, unameM string) (string, error) {
	if unameS != "Linux" {
		return "", fmt.Errorf("unsupported remote operating system %q", unameS)
	}
	switch unameM {
	case "x86_64", "amd64":
		return "linux-amd64", nil
	case "aarch64", "arm64":
		return "linux-arm64", nil
	default:
		return "", fmt.Errorf("unsupported remote architecture %q", unameM)
	}
}
func Paths(home, version, tool string) (versioned, current string) {
	base := home + "/.local/libexec/remote-xfer"
	return base + "/versions/" + version + "/" + tool, home + "/.local/bin/" + tool
}
