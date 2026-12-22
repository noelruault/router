package main

import (
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/noelruault/router"
)

// problemFile is what router reads out of a problem file. The person owns the file, so everything else in it is left to them.
type problemFile struct {
	title     string
	described bool // some text that is neither what was tried nor a question
	tried     bool
	asked     bool
	attempts  []attemptEntry
}

type attemptEntry struct {
	advisor string
	verdict string // "worked", "partly", "failed", "open", or "unclear" for a line that says something else
}

var (
	attemptHeading = regexp.MustCompile(`^## Attempt · \d{4}-\d{2}-\d{2} \d{2}:\d{2} · (\S.*)$`)
	// Nothing may follow the word: "worked, but it hangs again" is not a success, and no pattern can tell such reasons apart.
	verdictLine = regexp.MustCompile(`(?i)^verdict:\s*(worked|partly|failed|open)\s*\.?$`)
	heading     = regexp.MustCompile(`^(#{1,6})(?:\s+(.*))?$`)
	triedWords  = regexp.MustCompile(`\b(ruled out|tried)\b`)
	askedWords  = regexp.MustCompile(`\bquestions?\b`)
	listMarker  = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+`)
	fence       = regexp.MustCompile("^(?:(```+)[^`]*|(~~~+).*)$")
	placeholder = regexp.MustCompile(`<[^>]*>`)
	emphasis    = strings.NewReplacer("*", "", "_", "", "`", "")
)

const verdictPrompt = "Verdict: open\n<!-- Replace \"open\" with one word: worked, partly or failed. Write why on the line below it. -->\n"

func readProblem(text string) problemFile {
	const description, tried, questions, attempt = "description", "tried", "questions", "attempt"
	var problem problemFile
	section := description
	openFence, commented := "", false
	verdicts := 0
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		// Checked inside a code block or comment too, because one the person forgot to close would hide every later answer.
		if match := attemptHeading.FindStringSubmatch(line); match != nil {
			problem.attempts = append(problem.attempts, attemptEntry{match[1], "open"})
			section, openFence, commented, verdicts = attempt, "", false, 0
			continue
		}
		if openFence != "" {
			if strings.HasPrefix(line, openFence) && strings.Trim(line, openFence[:1]) == "" {
				openFence = ""
				continue
			}
		} else if match := fence.FindStringSubmatch(listMarker.ReplaceAllString(line, "")); match != nil {
			openFence = match[1] + match[2]
			continue
		}
		if openFence == "" {
			if start := strings.LastIndex(line, "<!--"); commented || start >= 0 {
				commented = !strings.Contains(line[max(start, 0):], "-->")
				if commented || start < 0 {
					continue
				}
			}
		}
		if match := heading.FindStringSubmatch(line); match != nil && openFence == "" {
			name, lower, subheading := match[2], strings.ToLower(match[2]), len(match[1]) > 2
			switch {
			case problem.title == "" && match[1] == "#":
				problem.title = name
				continue
			case subheading && (section == attempt || section == questions && strings.Contains(name, "?")):
			case strings.Contains(lower, "what happens"):
				section = description
				continue
			case triedWords.MatchString(lower):
				section = tried
				continue
			case askedWords.MatchString(lower):
				section = questions
				problem.asked = problem.asked || strings.Contains(name, "?")
				continue
			case !subheading:
				section = description
				continue
			}
		}
		if plain := strings.TrimLeft(emphasis.Replace(line), " -+"); section == attempt && openFence == "" && len(plain) >= 8 && strings.EqualFold(plain[:8], "verdict:") {
			current := &problem.attempts[len(problem.attempts)-1]
			current.verdict = "unclear"
			// Two verdicts on one answer do not say which one holds.
			if verdicts++; verdicts == 1 {
				if word := verdictLine.FindStringSubmatch(plain); word != nil {
					current.verdict = strings.ToLower(word[1])
				}
			}
			continue
		}
		if !strings.ContainsFunc(placeholder.ReplaceAllString(line, ""), unicode.IsLetter) {
			continue
		}
		switch section {
		case description:
			problem.described = true
		case tried:
			problem.tried = true
		case questions:
			problem.asked = true
		}
	}
	return problem
}

// missing names what an advisor would need and the file does not say. A file with an answer in it has been good enough once, so a follow-up is not held up.
func (p problemFile) missing() []string {
	if len(p.attempts) > 0 {
		return nil
	}
	var parts []string
	if !p.described {
		parts = append(parts, `what happens: the exact error or behaviour, and the command that shows it, under "## What happens"`)
	}
	if !p.tried {
		parts = append(parts, `what you already tried and how it went, under "## Ruled out" (write "nothing yet" if that is so)`)
	}
	if !p.asked {
		parts = append(parts, `a question, under "## Questions"`)
	}
	return parts
}

func (p problemFile) solved() bool {
	return slices.ContainsFunc(p.attempts, func(a attemptEntry) bool { return a.verdict == "worked" })
}

// listProblems is `router consult -list`: it reads the problem files of one directory and spends nothing. Exit codes: 0 = listed, 1 = a file could not be read, 2 = bad input.
func listProblems(args []string, stdout, stderr io.Writer) int {
	dir := "."
	if len(args) > 0 {
		dir = args[0]
	}
	if len(args) > 1 || strings.HasPrefix(dir, "-") {
		fmt.Fprintln(stderr, consultUsage)
		return 2
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	type score struct{ answers, worked, open int }
	scores := map[string]*score{}
	found, code := false, 0
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if filepath.Ext(path) != ".md" {
			continue
		}
		info, err := os.Stat(path)
		if err == nil && !info.Mode().IsRegular() {
			continue
		}
		var data []byte
		if err == nil {
			data, err = os.ReadFile(path)
		}
		if err != nil {
			fmt.Fprintln(stderr, err)
			code = 1
			continue
		}
		problem := readProblem(string(data))
		// Other markdown lives here too: a problem file has an answer, or the two sections nothing else has together.
		if len(problem.attempts) == 0 && !(problem.tried && problem.asked) {
			continue
		}
		found = true
		state := "open"
		if problem.solved() {
			state = "solved"
		}
		title := problem.title
		if title == "" {
			title = "(no title)"
		}
		fmt.Fprintf(stdout, "%-6s  %s  %s\n", state, printable(entry.Name()), printable(router.CapRunes(title, 100)))
		if len(problem.attempts) == 0 {
			fmt.Fprintln(stdout, "        nobody asked yet")
		}
		for i, attempt := range problem.attempts {
			name := printable(attempt.advisor)
			verdict := attempt.verdict
			if verdict == "unclear" {
				verdict = `unclear, so open (after "Verdict:" write one word: worked, partly or failed; the reason goes on the next line)`
			}
			fmt.Fprintf(stdout, "        %d. %s: %s\n", i+1, name, verdict)
			if scores[name] == nil {
				scores[name] = &score{}
			}
			scores[name].answers++
			switch attempt.verdict {
			case "worked":
				scores[name].worked++
			case "open", "unclear":
				scores[name].open++
			}
		}
	}
	if !found {
		fmt.Fprintf(stdout, "no problem files in %s\n", dir)
		return code
	}
	if len(scores) > 0 {
		fmt.Fprintln(stdout)
	}
	for _, name := range slices.Sorted(maps.Keys(scores)) {
		fmt.Fprintf(stdout, "%s: %d of %d answers worked, %d without a verdict\n", name, scores[name].worked, scores[name].answers, scores[name].open)
	}
	return code
}

// printable drops control and direction characters, which a file could use to rewrite what the terminal shows.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf) {
			return -1
		}
		return r
	}, text)
}
