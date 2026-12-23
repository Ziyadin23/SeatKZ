package telegram

import (
	"strings"
	"time"
)

// Day writes the date of t in loc, such as "Saturday 26 December".
func Day(t time.Time, loc *time.Location) string {
	return t.In(loc).Format("Monday 2 January")
}

// When writes t in loc, such as "Saturday 26 December, 18:00".
func When(t time.Time, loc *time.Location) string {
	return t.In(loc).Format("Monday 2 January, 15:04")
}

// Only the characters Telegram's HTML parse mode gives a meaning to.
var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

// Escape makes text from outside safe inside an HTML parse mode message.
func Escape(s string) string { return htmlEscaper.Replace(s) }
