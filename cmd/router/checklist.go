package main

import (
	"cmp"
	"os"
	"slices"
	"strings"

	"github.com/noelruault/router"
)

// box is one checklist line, open or ticked.
type box struct {
	line int    // index in the file's lines
	text string // what follows the checkbox
	open bool
}

func boxes(lines []string) []box {
	var found []box
	for i, line := range lines {
		t := strings.TrimSpace(line)
		open := router.Unchecked(t)
		if !open && !ticked(t) {
			continue
		}
		found = append(found, box{line: i, text: strings.TrimSpace(t[len("- [ ]"):]), open: open})
	}
	return found
}

func ticked(trimmed string) bool {
	for _, prefix := range []string{"- [x]", "- [X]", "* [x]", "* [X]"} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

// settle makes the checkboxes say what router knows after a cycle, whatever the cycle wrote in them.
// before is the checklist the walk chose its item from. That item, the first open one, is ticked when it passed; every other item open in before is open again, because the next run skips a ticked line and nobody checked that work.
// Lines the cycle added and items ticked before it are left alone.
func settle(path, before string, passed bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	was, now := boxes(strings.Split(before, "\n")), boxes(lines)
	home := align(was, now)

	current, changed := true, false
	for i, b := range was {
		if !b.open {
			continue
		}
		open := !(current && passed)
		current = false
		if home[i] < 0 || now[home[i]].open == open {
			continue
		}
		mark := "x"
		if open {
			mark = " "
		}
		n := now[home[i]].line
		at := strings.IndexByte(lines[n], '[') + 1
		lines[n] = lines[n][:at] + mark + lines[n][at+1:]
		changed = true
	}
	if !changed {
		return nil
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
}

// align returns, for each box in was, the index of the same item in now, or -1 when it is gone.
// A cycle may add, move and reword lines, and two items may share a text or a ticket id, so position comes first: unchanged lines anchor the comparison, and a reworded item is looked for between the anchors around it before anywhere else.
func align(was, now []box) []int {
	// common[i][j] is the longest run of unchanged texts was[i:] and now[j:] share, in order.
	common := make([][]int, len(was)+1)
	for i := range common {
		common[i] = make([]int, len(now)+1)
	}
	for i := len(was) - 1; i >= 0; i-- {
		for j := len(now) - 1; j >= 0; j-- {
			if was[i].text == now[j].text {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}

	home := make([]int, len(was))
	low, high := make([]int, len(was)), make([]int, len(was)) // where in now a reworded was[i] can be
	for i := range home {
		home[i] = -1
	}
	taken := make([]bool, len(now))
	gap, start := 0, 0
	closeGap := func(i, j int) {
		for ; gap < i; gap++ {
			low[gap], high[gap] = start, j
		}
	}
	i, j := 0, 0
	for i < len(was) && j < len(now) {
		switch {
		case was[i].text == now[j].text:
			closeGap(i, j)
			home[i], taken[j] = j, true
			i, j = i+1, j+1
			gap, start = i, j
		case common[i+1][j] >= common[i][j+1]:
			i++
		default:
			j++
		}
	}
	closeGap(len(was), len(now))

	// pair joins the most alike free lines first, until none is alike enough.
	type match struct {
		i, j int
		like float64
	}
	newWords := make([]map[string]bool, len(now))
	for j, b := range now {
		newWords[j] = map[string]bool{}
		for _, word := range strings.Fields(b.text) {
			newWords[j][word] = true
		}
	}
	pair := func(anywhere bool, enough float64) {
		var matches []match
		for i, b := range was {
			if home[i] >= 0 {
				continue
			}
			from, to := low[i], high[i]
			if anywhere {
				from, to = 0, len(now)
			}
			words := strings.Fields(b.text)
			for j := from; j < to; j++ {
				if taken[j] {
					continue
				}
				if like := likeness(b.text, now[j].text, words, newWords[j]); like >= enough {
					matches = append(matches, match{i, j, like})
				}
			}
		}
		slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(b.like, a.like) })
		for _, m := range matches {
			if home[m.i] < 0 && !taken[m.j] {
				home[m.i], taken[m.j] = m.j, true
			}
		}
	}
	pair(true, 1) // moved
	pair(false, 0.5)
	pair(true, 0.5) // moved and reworded
	return home
}

// likeness is the share of the old text's words the new text still has: 1 for the same text, 0 for another item.
// An item that lost its ticket id is another item, and one that kept it is the same however much else changed.
func likeness(old, new string, oldWords []string, newWords map[string]bool) float64 {
	if old == new {
		return 1
	}
	if len(oldWords) == 0 {
		return 0
	}
	kept := 0
	for _, word := range oldWords {
		if newWords[word] {
			kept++
		}
	}
	share := 0.99 * float64(kept) / float64(len(oldWords)) // below 1, which means unchanged
	if id := router.TicketID(old); id != "" {
		if strings.Contains(new, "`"+id+"`") {
			return max(share, 0.5)
		}
		if router.TicketID(new) != "" {
			return 0
		}
	}
	return share
}
