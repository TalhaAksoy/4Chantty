package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
)

// filterRowKind identifies selectable rows in the Filters overlay.
type filterRowKind int

const (
	filterRowWord filterRowKind = iota
	filterRowSubject
	filterRowAddWord
	filterRowAddSubject
	filterRowToggleReplies
	filterRowClear
)

// filterRow is one selectable entry in the Filters overlay.
type filterRow struct {
	Kind  filterRowKind
	Value string
}

// filterRows lays out the overlay: word filters, add-word action, subject
// filters, add-subject action, reply-collapse toggle, clear-all action.
func (m *Model) filterRows() []filterRow {
	rows := make([]filterRow, 0, len(m.lib.WordFilters)+len(m.lib.SubjectFilters)+4)
	for _, f := range m.lib.WordFilters {
		rows = append(rows, filterRow{Kind: filterRowWord, Value: f})
	}
	rows = append(rows, filterRow{Kind: filterRowAddWord})
	for _, f := range m.lib.SubjectFilters {
		rows = append(rows, filterRow{Kind: filterRowSubject, Value: f})
	}
	rows = append(rows, filterRow{Kind: filterRowAddSubject})
	rows = append(rows, filterRow{Kind: filterRowToggleReplies})
	rows = append(rows, filterRow{Kind: filterRowClear})
	return rows
}

// openFilters switches to the Filters management sub-view.
func (m *Model) openFilters() {
	m.overlay = overlayFilters
	m.filterCursor = 0
}

// filtersKey handles keys on the Filters overlay.
func (m *Model) filtersKey(msg tea.KeyMsg) tea.Cmd {
	rows := m.filterRows()
	m.filterCursor = clampInt(m.filterCursor, 0, len(rows)-1)
	cur := rows[m.filterCursor]

	switch msg.String() {
	case "esc", "q":
		m.closeOverlay()
		return nil
	case "j", "down":
		m.filterCursor = clampInt(m.filterCursor+1, 0, len(rows)-1)
		return nil
	case "k", "up":
		m.filterCursor = clampInt(m.filterCursor-1, 0, len(rows)-1)
		return nil
	case "g", "home":
		m.filterCursor = 0
		return nil
	case "G", "end":
		m.filterCursor = len(rows) - 1
		return nil
	case "enter", "l", " ":
		switch cur.Kind {
		case filterRowAddWord:
			return m.openPrompt(promptWordFilter, "Add word filter",
				"Hides catalog threads (and, with reply filtering on, thread replies) whose text contains this phrase.", "word or phrase")
		case filterRowAddSubject:
			return m.openPrompt(promptSubjectFilter, "Add subject filter",
				"Hides catalog threads whose subject contains this text.", "subject text")
		case filterRowToggleReplies:
			return m.setFilterReplies(!m.cfg.FilterReplies)
		case filterRowClear:
			if len(m.lib.WordFilters)+len(m.lib.SubjectFilters) == 0 {
				m.setStatus("No local filters to clear", statusInfo)
				return nil
			}
			m.lib.ClearFilters()
			m.filterCursor = clampInt(m.filterCursor, 0, len(m.filterRows())-1)
			m.afterFilterChange()
			m.setStatus("Cleared all local word and subject filters", statusOK)
			return m.persistLibrary()
		default:
			m.setStatus("Press x to remove this filter, or add a new one below", statusInfo)
			return nil
		}
	case "x", "d", "delete":
		switch cur.Kind {
		case filterRowWord:
			m.lib.RemoveWordFilter(cur.Value)
			m.filterCursor = clampInt(m.filterCursor, 0, len(m.filterRows())-1)
			m.afterFilterChange()
			m.setStatus(fmt.Sprintf("Removed word filter %q", cur.Value), statusOK)
			return m.persistLibrary()
		case filterRowSubject:
			m.lib.RemoveSubjectFilter(cur.Value)
			m.filterCursor = clampInt(m.filterCursor, 0, len(m.filterRows())-1)
			m.afterFilterChange()
			m.setStatus(fmt.Sprintf("Removed subject filter %q", cur.Value), statusOK)
			return m.persistLibrary()
		default:
			m.setStatus("Select a word or subject filter to remove it", statusInfo)
			return nil
		}
	}
	return nil
}

// viewFiltersOverlay renders the Filters overlay. It returns lines plus the
// line index of the cursor so the window can scroll to keep it visible.
func (m *Model) filterOverlayLines(innerW int) (lines []string, cursorLine int) {
	surface := m.styles.Surface
	sel := m.styles.selSt()
	rows := m.filterRows()
	m.filterCursor = clampInt(m.filterCursor, 0, len(rows)-1)
	cursorLine = -1

	rowLine := func(idx int, build func(s st) []rowPart) string {
		s := surface
		bar := "  "
		if idx == m.filterCursor {
			s = sel
			bar = "▌ "
		}
		parts := append([]rowPart{{bar, s.accentBold()}}, build(s)...)
		return renderRow(innerW, s.plain(), parts...)
	}
	addSelectable := func(idx int, build func(s st) []rowPart) {
		if idx == m.filterCursor {
			cursorLine = len(lines)
		}
		lines = append(lines, rowLine(idx, build))
	}
	addSection := func(title string) {
		lines = append(lines, renderRow(innerW, surface.plain(), rowPart{" " + title, surface.muted()}))
	}
	addEmpty := func(text string) {
		lines = append(lines, renderRow(innerW, surface.plain(), rowPart{"    " + text, surface.italicMuted()}))
	}

	// Word filters.
	wordCount := len(m.lib.WordFilters)
	addSection(fmt.Sprintf("Word filters (%d)", wordCount))
	if wordCount == 0 {
		addEmpty("(none)")
	}
	for i, f := range m.lib.WordFilters {
		idx, filter := i, f
		addSelectable(idx, func(s st) []rowPart {
			return []rowPart{
				{"[word] ", s.yellow()},
				{fmt.Sprintf("%q", filter), s.bold()},
				{"   x remove", s.muted()},
			}
		})
	}
	addWordIdx := wordCount
	addSelectable(addWordIdx, func(s st) []rowPart {
		return []rowPart{{"+ Add word filter…", s.accent().Bold(true)}}
	})

	// Subject filters.
	subjectStart := wordCount + 1
	subjectCount := len(m.lib.SubjectFilters)
	addSection(fmt.Sprintf("Subject filters (%d)", subjectCount))
	if subjectCount == 0 {
		addEmpty("(none)")
	}
	for j, f := range m.lib.SubjectFilters {
		idx, filter := subjectStart+j, f
		addSelectable(idx, func(s st) []rowPart {
			return []rowPart{
				{"[subject] ", s.yellow()},
				{fmt.Sprintf("%q", filter), s.bold()},
				{"   x remove", s.muted()},
			}
		})
	}
	addSubjectIdx := subjectStart + subjectCount
	addSelectable(addSubjectIdx, func(s st) []rowPart {
		return []rowPart{{"+ Add subject filter…", s.accent().Bold(true)}}
	})

	// Options.
	addSection("Options")
	toggleIdx := addSubjectIdx + 1
	addSelectable(toggleIdx, func(s st) []rowPart {
		val, sty := "off", s.muted()
		if m.cfg.FilterReplies {
			val, sty = "on", s.green().Bold(true)
		}
		return []rowPart{
			{"Hide matching replies in threads: ", s.plain()},
			{val, sty},
			{"  (Enter toggles)", s.muted()},
		}
	})
	clearIdx := toggleIdx + 1
	addSelectable(clearIdx, func(s st) []rowPart {
		return []rowPart{{"Clear all local filters", s.yellow().Bold(true)}}
	})

	return lines, cursorLine
}

func (m *Model) viewFiltersOverlay() string {
	boxW := overlayBoxWidth(m.width, 88)
	innerW := maxInt(10, boxW-4)
	lines, cursorLine := m.filterOverlayLines(innerW)
	maxLines := clampInt(m.bodyHeight-11, 4, 20)
	start := 0
	if len(lines) > maxLines {
		if cursorLine >= maxLines {
			start = cursorLine - maxLines + 1
		}
		if start > len(lines)-maxLines {
			start = len(lines) - maxLines
		}
		if start < 0 {
			start = 0
		}
		end := start + maxLines
		if end > len(lines) {
			end = len(lines)
		}
		lines = lines[start:end]
	}
	active := len(m.lib.WordFilters) + len(m.lib.SubjectFilters)
	title := fmt.Sprintf("Filters · %d active · saved to library.toml", active)
	hints := "j/k select · Enter add/toggle · x remove filter · Esc close"
	return m.overlayBox(title, lines, hints, boxW, nil, m.styles.T.BorderFocus)
}
