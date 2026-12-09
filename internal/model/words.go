package model

import (
	"strconv"
	"unicode"
	"unicode/utf8"
)

// Capitalize is text with its first letter in upper case.
func Capitalize(text string) string {
	r, size := utf8.DecodeRuneInString(text)
	if size == 0 || r == utf8.RuneError {
		return text
	}
	return string(unicode.ToUpper(r)) + text[size:]
}

// CloseReasonWords is the words of an Issue's close reason code; an unknown code comes back as it is.
func CloseReasonWords(code string) string {
	switch code {
	case "done":
		return "Done"
	case "wontfix":
		return "Won't do"
	case "duplicate":
		return "Duplicate"
	case "superseded":
		return "Superseded"
	case "audit-no-change":
		return "No change needed"
	}
	return code
}

// RelationWords is the lowercase words of a link relation, which follows a muted lead; an unknown code comes back as it is.
func RelationWords(code string) string {
	switch code {
	case "blocks":
		return "blocks"
	case "blocked_by":
		return "blocked by"
	case "parent":
		return "parent"
	case "child":
		return "child"
	case "related":
		return "related"
	}
	return code
}

// Noun is the noun alone for n: one when n is 1, else many, which defaults to one+"s".
func Noun(n int, one, many string) string {
	if n == 1 {
		return one
	}
	if many == "" {
		return one + "s"
	}
	return many
}

// Count is n with its noun: "1 daemon", "3 daemons", "0 daemons".
func Count(n int, one, many string) string { return strconv.Itoa(n) + " " + Noun(n, one, many) }

// RefName names an Issue the way the Pane's Collection sees it: "#short" inside the Project Collection of its own
// Project, "project#short" for an Issue of another Project and in Collections that span Projects.
func (m Model) RefName(projectName, shortID string) string {
	if projectName == "" || m.Collection.IsProject() && m.Collection.Title == projectName {
		return "#" + shortID
	}
	return projectName + "#" + shortID
}
