package db

import (
	"strings"
	"unicode"
)

// The index read side. A user query arrives as text from a search box — "c++",
// "guru-picture", "100%", "a:b" — and the index is FTS5 over page text plus a
// LIKE over tag text. Neither understands "text from a search box": FTS5 reads
// "-", "+", "*", ":", "%", "(", quotes and NEAR/OR/AND as syntax, and LIKE
// reads "%" and "_" as wildcards.
//
// So the query is never passed through. searchTokens splits it into words, and
// each rendering below is built from those words alone, which is what makes
// "a:b" a search for two words rather than a column filter error. Every FTS5
// operator a query can contain is a non-word character, so it becomes a
// separator and cannot reach the index as syntax.

// searchTokens splits a user query into the words the index looks for. A word
// is a run of letters, digits and combining marks; everything else separates
// words and is dropped.
func searchTokens(query string) []string {
	var tokens []string
	var word []rune
	alnum := false
	flush := func() {
		if alnum {
			tokens = append(tokens, string(word))
		}
		word = word[:0]
		alnum = false
	}
	for _, r := range query {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			word = append(word, r)
			alnum = true
		case unicode.IsMark(r) && len(word) > 0:
			word = append(word, r)
		default:
			flush()
		}
	}
	flush()
	return tokens
}

// ftsMatch renders words as an FTS5 MATCH expression: each word a quoted string
// literal, juxtaposed so every word must match. A quoted literal is inert — no
// character inside it is read as FTS5 syntax — and the words carry no quote of
// their own, so the expression cannot be broken.
//
// A word of two runes or more also matches as a prefix, which is what makes the
// first word of a compound findable: "quarter" reaches "quarterly". A one-rune
// word matches exactly, because a prefix star on a single letter finds every
// word that starts with it: "c++" tokenizes to "c", and "c"* also matched "chart".
func ftsMatch(tokens []string) string {
	quoted := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		part := `"` + tok + `"`
		if len([]rune(tok)) > 1 {
			part += "*" // outside the quotes: a prefix, not the word "quarter*"
		}
		quoted = append(quoted, part)
	}
	return strings.Join(quoted, " ")
}

// likeWildcardEscaper escapes the three characters LIKE reads as syntax, so a
// word is matched as text. The pattern must be built with ESCAPE '\'.
var likeWildcardEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// tagLike renders words as a match over tag name and description: one OR'd
// clause per word, each a pair of literal LIKE patterns. The returned args are
// in placeholder order.
func tagLike(tokens []string) (string, []any) {
	clauses := make([]string, 0, len(tokens))
	args := make([]any, 0, len(tokens)*2)
	for _, tok := range tokens {
		pattern := "%" + likeWildcardEscaper.Replace(tok) + "%"
		clauses = append(clauses, `(t.name LIKE ? ESCAPE '\' OR t.description LIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern)
	}
	return "(" + strings.Join(clauses, " OR ") + ")", args
}

// pageMatch is the index clause: pages whose own indexed text matches every
// word, or whose attached tags match one of them. A query with no words in it
// matches nothing — an empty box is not a search for everything.
func pageMatch(query string) (string, []any) {
	tokens := searchTokens(query)
	if len(tokens) == 0 {
		return "0", nil
	}
	tagClause, tagArgs := tagLike(tokens)

	args := make([]any, 0, 1+len(tagArgs))
	args = append(args, ftsMatch(tokens))
	args = append(args, tagArgs...)

	return "(p.id IN (SELECT rowid FROM pages_fts WHERE pages_fts MATCH ?)" +
		" OR p.id IN (SELECT DISTINCT pt.page_id FROM page_tags pt" +
		" JOIN tags t ON t.id = pt.tag_id WHERE " + tagClause + "))", args
}

// pageWhere renders the WHERE body every page list shares, so a filter means
// one thing across the CLI, the API, and the dashboard. The caller's query must
// alias the pages table as p.
func pageWhere(filter PageFilter) (string, []any) {
	clauses := []string{"1=1"}
	var args []any

	// A search box with only spaces in it is an empty search box, which is what
	// the dashboard's client-side filter already assumes.
	if strings.TrimSpace(filter.Query) != "" {
		match, matchArgs := pageMatch(filter.Query)
		clauses = append(clauses, match)
		args = append(args, matchArgs...)
	}
	if filter.Status != "" {
		clauses = append(clauses, "p.status = ?")
		args = append(args, filter.Status)
	}
	if filter.WorkspaceSlug != "" {
		clauses = append(clauses, "p.workspace_id IN (SELECT id FROM workspaces WHERE name = ?)")
		args = append(args, filter.WorkspaceSlug)
	}
	if filter.TagName != "" {
		clauses = append(clauses, "p.id IN (SELECT pt.page_id FROM page_tags pt JOIN tags t ON t.id = pt.tag_id WHERE t.name = ?)")
		args = append(args, filter.TagName)
	}
	if filter.Format != "" {
		clauses = append(clauses, "COALESCE(p.format, 'html') = ?")
		args = append(args, filter.Format)
	}
	return strings.Join(clauses, " AND "), args
}
