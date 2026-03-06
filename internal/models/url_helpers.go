package models

import "strings"

func joinURLPath(basePath, suffix string) string {
	base := strings.TrimRight(basePath, "/")
	suf := "/" + strings.TrimLeft(suffix, "/")
	if base == "" {
		return suf
	}
	return base + suf
}
