package app

import (
	"net/url"
	"regexp"

	"strings"
)

var ytIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// ParseYouTubeID accepts a raw video id or any common YouTube URL form
// (watch?v=, youtu.be/, /embed/, /shorts/, /live/).
func ParseYouTubeID(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if ytIDRe.MatchString(s) {
		return s, true
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	host = strings.TrimPrefix(host, "www.")
	host = strings.TrimPrefix(host, "m.")

	var id string
	switch host {
	case "youtu.be":
		id = strings.Trim(u.Path, "/")
	case "youtube.com", "youtube-nocookie.com":
		if u.Path == "/watch" {
			id = u.Query().Get("v")
		} else {
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) == 2 && (parts[0] == "embed" || parts[0] == "shorts" || parts[0] == "live") {
				id = parts[1]
			}
		}
	}
	if ytIDRe.MatchString(id) {
		return id, true
	}
	return "", false
}
