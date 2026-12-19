package rte

import "strings"

// mdShape is a line's runs as Markdown can spell them. Emphasis cannot
// start or end on a space ("Hello** world**" is not bold in Markdown), so a
// mark's leading and trailing spaces move outside it; and a link must have
// words, so a link on nothing but spaces keeps the spaces and loses the
// address. Bold is trimmed inside each link and italic inside each bold
// stretch, since the writer nests link outside bold outside italic.
func mdShape(runs []run) []run {
	rs := mergeRuns(runs)
	for index := 0; index < len(rs); {
		limit := index + 1
		for limit < len(rs) && rs[limit].href == rs[index].href {
			limit++
		}
		if rs[index].href != "" && blank(rs[index:limit]) {
			for pos := index; pos < limit; pos++ {
				rs[pos].href = ""
			}
		}
		index = limit
	}
	rs = unmarkEdges(mergeRuns(rs),
		func(part run) bool { return part.bold },
		func(part *run) { part.bold = false },
		func(left, right run) bool { return left.href == right.href })
	rs = unmarkEdges(
		rs,
		func(part run) bool { return part.italic },
		func(part *run) { part.italic = false },
		func(left, right run) bool {
			return left.href == right.href && left.bold == right.bold
		},
	)
	return mergeRuns(rs)
}

// unmarkEdges clears a mark from the spaces at each end of every stretch of
// runs that carries it (a stretch being runs that have it and are alike).
func unmarkEdges(
	rs []run,
	has func(run) bool,
	clear func(*run),
	alike func(left, right run) bool,
) []run {
	out := make([]run, 0, len(rs)+2)
	for index := 0; index < len(rs); {
		if !has(rs[index]) {
			out = append(out, rs[index])
			index++
			continue
		}
		limit := index + 1
		for limit < len(rs) && has(rs[limit]) && alike(rs[index], rs[limit]) {
			limit++
		}
		group := append([]run(nil), rs[index:limit]...)
		head, group, tail := clearEdges(group, clear)
		out = append(out, head...)
		out = append(out, group...)
		out = append(out, tail...)
		index = limit
	}
	return out
}

func clearEdges(group []run, clear func(*run)) (head, middle, tail []run) {
	for len(group) > 0 {
		text := group[0].text
		spaces := len(text) - len(strings.TrimLeft(text, htmlSpace))
		if spaces == 0 {
			break
		}
		sp := group[0]
		sp.text = text[:spaces]
		clear(&sp)
		head = append(head, sp)
		if spaces < len(text) {
			group[0].text = text[spaces:]
			break
		}
		group = group[1:]
	}
	for len(group) > 0 {
		text := group[len(group)-1].text
		spaces := len(strings.TrimRight(text, htmlSpace))
		if spaces == len(text) {
			break
		}
		sp := group[len(group)-1]
		sp.text = text[spaces:]
		clear(&sp)
		tail = append([]run{sp}, tail...)
		if spaces > 0 {
			group[len(group)-1].text = text[:spaces]
			break
		}
		group = group[:len(group)-1]
	}
	return head, group, tail
}
