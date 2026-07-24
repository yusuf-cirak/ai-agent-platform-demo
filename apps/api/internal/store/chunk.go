package store

import "strings"

// MDSection is a heading-anchored slice of markdown (a recall unit).
type MDSection struct {
	Heading string
	Text    string
}

// ChunkMarkdown splits markdown into heading-anchored sections (better recall units than
// blind fixed-size). Oversized sections fall back to the char chunker, keeping the heading.
// Lives in store (not api) so both the HTTP ingest path and the gRPC kb_write path reuse it
// without api<-runtimesvc import cycles.
func ChunkMarkdown(md string) []MDSection {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var secs []MDSection
	heading := ""
	var buf strings.Builder
	flush := func() {
		if strings.TrimSpace(buf.String()) != "" {
			secs = append(secs, MDSection{heading, strings.TrimSpace(buf.String())})
		}
		buf.Reset()
	}
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "# ") || strings.HasPrefix(t, "## ") || strings.HasPrefix(t, "### ") {
			flush()
			heading = strings.TrimSpace(strings.TrimLeft(t, "#"))
		}
		buf.WriteString(ln + "\n")
	}
	flush()
	if len(secs) == 0 {
		return []MDSection{{"", strings.TrimSpace(md)}}
	}
	out := make([]MDSection, 0, len(secs))
	for _, sc := range secs {
		if len(sc.Text) <= 1500 {
			out = append(out, sc)
			continue
		}
		for _, c := range ChunkText(sc.Text, 1200) {
			out = append(out, MDSection{sc.Heading, c})
		}
	}
	return out
}

// ChunkText packs paragraphs (split on blank lines) into chunks up to ~size chars.
// ponytail: naive char-based chunker; swap for token-aware splitting if recall suffers.
func ChunkText(text string, size int) []string {
	paras := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n")
	var chunks []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			chunks = append(chunks, strings.TrimSpace(cur.String()))
			cur.Reset()
		}
	}
	for _, p := range paras {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if cur.Len()+len(p)+2 > size && cur.Len() > 0 {
			flush()
		}
		if len(p) > size { // a single huge paragraph -> hard-split
			flush()
			for len(p) > size {
				chunks = append(chunks, p[:size])
				p = p[size:]
			}
		}
		if p != "" {
			if cur.Len() > 0 {
				cur.WriteString("\n\n")
			}
			cur.WriteString(p)
		}
	}
	flush()
	if len(chunks) == 0 {
		return []string{strings.TrimSpace(text)}
	}
	return chunks
}
