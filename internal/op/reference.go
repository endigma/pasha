package op

import (
	"regexp"
	"strings"
)

// entry is a vault or an item.
type entry struct{ id, title string }

// A reference permits only these characters. The comma separates references in
// PASHA_SSH_AGENT_KEYS, and it is not one of them.
var validTitle = regexp.MustCompile(`^[A-Za-z0-9_.-]+( +[A-Za-z0-9_.-]+)*$`)

// referenceNames returns the name of each entry in a reference. That is the
// title, or the ID when the title is not valid or not unique.
func referenceNames(entries []entry) []string {
	count := map[string]int{}
	for _, e := range entries {
		count[strings.ToLower(e.title)]++
	}

	names := make([]string, 0, len(entries))

	for _, e := range entries {
		name := e.title
		if !validTitle.MatchString(name) || count[strings.ToLower(name)] > 1 {
			name = e.id
		}

		names = append(names, name)
	}

	return names
}
