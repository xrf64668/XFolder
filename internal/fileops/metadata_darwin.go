package fileops

import "strings"

func preserveAttribute(name string) bool {
	return strings.HasPrefix(name, "user.") || strings.HasPrefix(name, "com.apple.metadata:") ||
		name == "com.apple.FinderInfo" || name == "com.apple.ResourceFork" || name == "com.apple.quarantine"
}
