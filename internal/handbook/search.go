package handbook

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// doc is one searchable unit: a section of an article.
type doc struct {
	article    *Article
	section    Section
	title      string
	words      []string // lowercase words of the body
	titleWords []string
	art        []string
	chap       []string
	keys       []string
	raw        []string // body words as written
}

// Hit is one search result.
type Hit struct {
	Article *Article
	Chapter *Chapter
	Section Section
	// Title is the section heading, or the article title for the introduction.
	Title   string
	Snippet []Segment
	Score   float64
	// Ref is chapter/article or chapter/article#anchor.
	Ref string
}

// Segment is a piece of a snippet; Match marks a found term.
type Segment struct {
	Text  string
	Match bool
}

// GlossaryHit is a glossary entry that matched.
type GlossaryHit struct {
	Term string
	Text string
	Ref  string
}

// Results is the answer to a search.
type Results struct {
	Hits     []Hit
	Glossary []GlossaryHit
	// AlsoFound are spellings and synonyms that matched besides the terms
	// as typed, e.g. "SSH-Schlüssel" for "Schlüssel".
	AlsoFound []string
	Terms     []string
}

var wordRe = regexp.MustCompile(`[\p{L}\p{N}][\p{L}\p{N}_.-]*[\p{L}\p{N}]|[\p{L}\p{N}]`)

func words(s string) []string { return wordRe.FindAllString(s, -1) }

func lower(ws []string) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = strings.ToLower(w)
	}
	return out
}

func (l *Library) index() {
	l.docs = nil
	for _, c := range l.Chapters {
		if c.Slug == GlossaryChapter {
			continue
		}
		for _, a := range c.Articles {
			for _, s := range a.Sections {
				title := s.Title
				if s.ID == "" {
					title = a.Title
				}
				body := s.Text
				if s.ID == "" && a.Summary != "" {
					body = a.Summary + "\n" + body
				}
				raw := words(body)
				l.docs = append(l.docs, doc{article: a, section: s, title: title, words: lower(raw), raw: raw,
					titleWords: lower(words(title)), art: lower(words(a.Title)), chap: lower(words(c.Title)),
					keys: lower(words(strings.Join(a.Keywords, " ")))})
			}
		}
	}
}

// matches reports whether term occurs in word at the start of a word part:
// "schlüssel" matches "schlüssel", "schlüsseln" and "ssh-schlüssel", but not
// "verschlüsselt".
func matches(word, term string) bool {
	if len([]rune(term)) < 3 {
		return word == term
	}
	return partIndex(word, term, 0) >= 0
}

// partIndex returns the byte index of the first occurrence of term in s at
// or after from that starts a word part, or -1.
func partIndex(s, term string, from int) int {
	for from <= len(s) {
		i := strings.Index(s[from:], term)
		if i < 0 {
			return -1
		}
		i += from
		if i == 0 || strings.ContainsRune("-_./ ", rune(s[i-1])) || !isWordByte(s, i) {
			return i
		}
		from = i + 1
	}
	return -1
}

// isWordByte reports whether the rune ending right before i is a letter or
// digit.
func isWordByte(s string, i int) bool {
	r := []rune(s[:i])
	if len(r) == 0 {
		return false
	}
	c := r[len(r)-1]
	return unicode.IsLetter(c) || unicode.IsDigit(c)
}

func count(ws []string, term string) int {
	n := 0
	for _, w := range ws {
		if matches(w, term) {
			n++
		}
	}
	return n
}

// variants returns a term and its synonyms.
func (l *Library) variants(term string) []string {
	out := []string{term}
	for _, g := range l.synonyms {
		if slices.Contains(g, term) {
			for _, s := range g {
				if !slices.Contains(out, s) {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

func (d *doc) termScore(variants []string) float64 {
	best := 0.0
	for i, v := range variants {
		s := 6*float64(count(d.titleWords, v)) + 3*float64(count(d.art, v)) + 4*float64(count(d.keys, v)) +
			2*float64(count(d.chap, v)) + float64(min(count(d.words, v), 5))
		if i > 0 {
			s *= 0.8
		}
		best = max(best, s)
	}
	return best
}

// Terms splits a query into lowercase search terms.
func Terms(q string) []string {
	var out []string
	for _, w := range lower(words(q)) {
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

// Search finds sections matching all terms of q (or, failing that, the
// most terms), at most two per article, best first.
func (l *Library) Search(q string, limit int) Results {
	terms := Terms(q)
	res := Results{Terms: terms}
	if len(terms) == 0 {
		return res
	}
	vars := make([][]string, len(terms))
	for i, t := range terms {
		vars[i] = l.variants(t)
	}
	type scored struct {
		d       *doc
		score   float64
		matched int
	}
	var all []scored
	bestMatched := 0
	for i := range l.docs {
		d := &l.docs[i]
		var total float64
		matched := 0
		for _, v := range vars {
			if s := d.termScore(v); s > 0 {
				total += s
				matched++
			}
		}
		if matched == 0 {
			continue
		}
		bestMatched = max(bestMatched, matched)
		all = append(all, scored{d, total, matched})
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].matched != all[j].matched {
			return all[i].matched > all[j].matched
		}
		return all[i].score > all[j].score
	})
	perArticle := map[string]int{}
	found := map[string]int{}
	foundAs := map[string]string{}
	allVariants := slices.Concat(vars...)
	addHit := func(sc scored) {
		a := sc.d.article
		perArticle[a.Slug]++
		ref := a.Slug
		if sc.d.section.ID != "" {
			ref += "#" + sc.d.section.ID
		}
		res.Hits = append(res.Hits, Hit{Article: a, Chapter: l.ChapterOf(a), Section: sc.d.section, Title: sc.d.title,
			Snippet: snippet(sc.d.section, a, allVariants), Score: sc.score, Ref: ref})
		for i, w := range sc.d.words {
			for _, v := range allVariants {
				// Synonyms that matched and compounds that end in a term
				// ("SSH-Schlüssel"), not plain inflections or prefixes.
				synonym := w == v && !slices.Contains(terms, v)
				compound := strings.ContainsAny(w, "-_.") && partIndex(w, v, 1) > 0
				if len([]rune(v)) >= 3 && (synonym || compound) && !slices.Contains(terms, w) {
					found[w]++
					if _, ok := foundAs[w]; !ok {
						foundAs[w] = sc.d.raw[i]
					}
				}
			}
		}
	}
	// Sections with all terms first; with three or more terms and few full
	// matches, sections missing one term follow.
	need := []int{bestMatched}
	if len(terms) >= 3 && bestMatched > 1 {
		need = append(need, bestMatched-1)
	}
	for pass, n := range need {
		if pass > 0 && len(res.Hits) >= 5 {
			break
		}
		upTo := limit
		if pass > 0 {
			upTo = min(limit, 8)
		}
		for _, sc := range all {
			if len(res.Hits) >= upTo {
				break
			}
			if sc.matched != n || perArticle[sc.d.article.Slug] >= 2 {
				continue
			}
			addHit(sc)
		}
	}
	type kv struct {
		k string
		n int
	}
	var fs []kv
	for k, n := range found {
		fs = append(fs, kv{k, n})
	}
	sort.Slice(fs, func(i, j int) bool {
		if fs[i].n != fs[j].n {
			return fs[i].n > fs[j].n
		}
		return fs[i].k < fs[j].k
	})
	for _, f := range fs {
		if len(res.AlsoFound) >= 3 {
			break
		}
		res.AlsoFound = append(res.AlsoFound, foundAs[f.k])
	}
	res.Glossary = l.searchGlossary(vars, 4)
	return res
}

func (l *Library) searchGlossary(vars [][]string, limit int) []GlossaryHit {
	type g struct {
		hit   GlossaryHit
		score float64
	}
	var out []g
	for _, c := range l.Chapters {
		if c.Slug != GlossaryChapter {
			continue
		}
		for _, a := range c.Articles {
			for _, s := range a.Sections {
				if s.ID == "" {
					continue
				}
				tw, bw := lower(words(s.Title)), lower(words(s.Text))
				var score float64
				for _, vs := range vars {
					for _, v := range vs {
						score += 5*float64(count(tw, v)) + 0.5*float64(min(count(bw, v), 2))
					}
					if strings.EqualFold(s.Title, vs[0]) {
						score += 5
					}
				}
				if score > 0 {
					out = append(out, g{GlossaryHit{Term: s.Title, Text: firstParagraph(s.Text), Ref: a.Slug + "#" + s.ID}, score})
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	var hits []GlossaryHit
	for _, o := range out {
		if len(hits) >= limit || (len(hits) > 0 && o.score < 2) {
			break
		}
		hits = append(hits, o.hit)
	}
	return hits
}

func firstParagraph(s string) string {
	p, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return p
}

// Glossary returns all glossary entries.
func (l *Library) Glossary() []GlossaryHit {
	var out []GlossaryHit
	for _, c := range l.Chapters {
		if c.Slug != GlossaryChapter {
			continue
		}
		for _, a := range c.Articles {
			for _, s := range a.Sections {
				if s.ID != "" {
					out = append(out, GlossaryHit{Term: s.Title, Text: firstParagraph(s.Text), Ref: a.Slug + "#" + s.ID})
				}
			}
		}
	}
	return out
}

const snippetLen = 210

// snippet cuts a piece of the section around the first match and marks
// every match in it.
func snippet(s Section, a *Article, variants []string) []Segment {
	text := s.Text
	if s.ID == "" && a.Summary != "" {
		text = a.Summary
	}
	text = strings.Join(strings.Fields(strings.NewReplacer("\n- ", " · ").Replace(strings.TrimPrefix(text, "- "))), " ")
	rs := []rune(text)
	lr := []rune(strings.ToLower(text))
	first := -1
	for _, v := range variants {
		if len([]rune(v)) < 3 {
			continue
		}
		for i := runeIndex(lr, []rune(v), 0); i >= 0; i = runeIndex(lr, []rune(v), i+1) {
			if i == 0 || !unicode.IsLetter(lr[i-1]) && !unicode.IsDigit(lr[i-1]) {
				if first < 0 || i < first {
					first = i
				}
				break
			}
		}
	}
	start := 0
	if first > 70 {
		start = first - 60
		for start < first && !unicode.IsSpace(rs[start]) {
			start++
		}
	}
	end := min(len(rs), start+snippetLen)
	if end < len(rs) {
		for end > start+snippetLen/2 && !unicode.IsSpace(rs[end-1]) {
			end--
		}
	}
	piece, lp := rs[start:end], lr[start:end]
	var segs []Segment
	if start > 0 {
		segs = append(segs, Segment{Text: "… "})
	}
	last := 0
	for i := 0; i < len(piece); {
		hit := 0
		for _, v := range variants {
			vr := []rune(v)
			if len(vr) >= 3 && i+len(vr) <= len(lp) && string(lp[i:i+len(vr)]) == v && len(vr) > hit &&
				(i == 0 || !unicode.IsLetter(lp[i-1]) && !unicode.IsDigit(lp[i-1])) {
				hit = len(vr)
			}
		}
		if hit == 0 {
			i++
			continue
		}
		// Mark the rest of the word too ("Backups" for "backup").
		for i+hit < len(piece) && (unicode.IsLetter(piece[i+hit]) || unicode.IsDigit(piece[i+hit])) {
			hit++
		}
		if i > last {
			segs = append(segs, Segment{Text: string(piece[last:i])})
		}
		segs = append(segs, Segment{Text: string(piece[i : i+hit]), Match: true})
		i += hit
		last = i
	}
	tail := string(piece[last:])
	if end < len(rs) {
		tail = strings.TrimRight(tail, " ,.;:") + " …"
	}
	if tail != "" {
		segs = append(segs, Segment{Text: tail})
	}
	return segs
}

func runeIndex(hay, needle []rune, from int) int {
	for i := from; i+len(needle) <= len(hay); i++ {
		if string(hay[i:i+len(needle)]) == string(needle) {
			return i
		}
	}
	return -1
}
