package tui

import (
	"sort"
	"strings"

	"github.com/howells/monogrove/internal/scanner"
)

// buildFilteredItems builds the package list from the current scope, filter text
// and scan result.
func (m *Model) buildFilteredItems() {
	if m.scanResult == nil {
		m.filteredItems = nil
		return
	}

	var items []listItem
	for _, spread := range m.spreads {
		switch m.scope {
		case ScopeOutdated:
			if spread.WorstSeverity <= scanner.Current {
				continue
			}
		case ScopeInternal:
			if !spread.IsInternal {
				continue
			}
		}
		items = append(items, listItem{
			key:     spread.Name,
			primary: spread.Name,
			sortVal: spread.ProjectCount,
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].sortVal != items[j].sortVal {
			return items[i].sortVal > items[j].sortVal
		}
		return items[i].primary < items[j].primary
	})

	if m.filterText != "" {
		var filtered []listItem
		lower := strings.ToLower(m.filterText)
		for _, item := range items {
			if strings.Contains(strings.ToLower(item.primary), lower) {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}

	m.filteredItems = items

	if m.cursor >= len(items) {
		m.cursor = 0
	}
	if m.scrollY >= len(items) {
		m.scrollY = 0
	}
}

// ensureVisible adjusts scrollY so the cursor is visible in the workspace
// sidebar viewport.
func (m *Model) ensureVisible() {
	viewportHeight := m.listRows()
	if m.cursor < m.scrollY {
		m.scrollY = m.cursor
	}
	if m.cursor >= m.scrollY+viewportHeight {
		m.scrollY = m.cursor - viewportHeight + 1
	}
	// A taller window should show more rows, not blank space after the last one.
	m.scrollY = max(0, min(m.scrollY, len(m.filteredItems)-viewportHeight))
}
