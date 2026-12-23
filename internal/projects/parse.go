package projects

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// header reads the simple "key: value" lines between two "---" lines at the
// start of a file.
func header(text string) map[string]string {
	v, first := map[string]string{}, true
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		line = strings.TrimRight(line, "\r\n ")
		if first {
			if line != "---" {
				return nil
			}
			first = false
			continue
		}
		if line == "---" {
			return v
		}
		k, s, ok := strings.Cut(line, ":")
		if !ok || k == "" || k[0] == ' ' || k[0] == '#' {
			continue
		}
		s = strings.TrimSpace(s)
		if len(s) > 1 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
			s = s[1 : len(s)-1]
		} else if s, _, _ = strings.Cut(s, " #"); strings.HasPrefix(s, "#") {
			s = ""
		}
		v[k] = strings.TrimSpace(s)
	}
	return nil // it never ended
}

func (s *Status) count(texts []string) {
	by, unknown := map[string]*Milestone{}, 0
	for _, text := range texts {
		h := header(text)
		if h["id"] == "" || h["status"] == "" || h["type"] == "epic" {
			continue
		}
		name := clean(h["milestone"], 40)
		if name == "" {
			name = "none"
		}
		var one Milestone
		switch h["status"] {
		case "done":
			one.Done = 1
		case "in-progress":
			one.Active = 1
		case "blocked", "needs-discussion":
			one.Waiting = 1
		case "open":
			one.Open = 1
		case "dropped":
			continue
		default:
			unknown++
			continue
		}
		if by[name] == nil {
			by[name] = &Milestone{Name: name}
		}
		by[name].add(one)
		s.Total.add(one)
		if one.Done == 0 {
			s.Tasks = append(s.Tasks, Task{clean(h["id"], 20), clean(h["title"], 200), name, h["status"], clean(h["priority"], 20)})
		}
	}
	for _, m := range by {
		s.Milestones = append(s.Milestones, *m)
	}
	slices.SortFunc(s.Milestones, func(a, b Milestone) int { return strings.Compare(a.Name, b.Name) })
	order := []string{"in-progress", "blocked", "needs-discussion", "open"}
	slices.SortFunc(s.Tasks, func(a, b Task) int {
		if d := slices.Index(order, a.Status) - slices.Index(order, b.Status); d != 0 {
			return d
		}
		if d := strings.Compare(a.Milestone, b.Milestone); d != 0 {
			return d
		}
		return strings.Compare(a.ID, b.ID)
	})
	if unknown > 0 {
		s.Warnings = append(s.Warnings, fmt.Sprintf("%d task files have a status that isn't known; they aren't counted.", unknown))
	}
}

func (m *Milestone) add(o Milestone) {
	m.Done += o.Done
	m.Active += o.Active
	m.Waiting += o.Waiting
	m.Open += o.Open
}

// section is the text under a Markdown heading, up to the next one of its
// level or higher.
func section(text, title string) string {
	const most = 6000
	var b strings.Builder
	level, code := 0, false
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			code = !code
		}
		if rest := strings.TrimLeft(line, "#"); !code && len(rest) < len(line) && strings.HasPrefix(rest, " ") {
			n := len(line) - len(rest)
			if level > 0 && n <= level {
				break
			}
			if level == 0 && strings.EqualFold(strings.TrimSpace(rest), title) {
				level = n
				continue
			}
		}
		if level > 0 {
			b.WriteString(strings.TrimRight(plain(line), " ") + "\n")
			if b.Len() > most {
				b.WriteString("…")
				break
			}
		}
	}
	return strings.Trim(b.String(), "\n")
}

// plain drops characters that could disturb the page or its reading order.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if unicode.Is(unicode.C, r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
}

// clean makes one short line of a text.
func clean(s string, most int) string {
	s = strings.Join(strings.Fields(plain(strings.ReplaceAll(s, "\n", " "))), " ")
	if r := []rune(s); len(r) > most {
		s = string(r[:most-1]) + "…"
	}
	return s
}
