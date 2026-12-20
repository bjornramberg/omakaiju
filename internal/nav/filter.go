package nav

import (
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bjornramberg/omakaiju/internal/fs"
)

// FilterEntries narrows a listing by the pane's filter string.
//
// The string is split on whitespace. A token that names a criterion filters
// the listing by entry metadata:
//
//	ext:<ext>            name extension equals (case-insensitive, leading dot optional)
//	kind:dir|kind:file   entry kind
//	size:<op><n>[b|k|m|g] size comparison; op is >, <, >=, <= or = (plain number)
//	newer:<n>d           modified within the last n days
//	older:<n>d           modified more than n days ago
//
// Remaining tokens are case-insensitive substrings of the name and are ANDed
// with each other and with every criterion. When no token is a valid criterion
// the whole string is matched as one substring, exactly as before, so a search
// containing spaces or a colon keeps working. A token with a criterion prefix
// but a malformed value (such as size:abc or kind:banana) is treated as a
// plain substring.
func FilterEntries(files []fs.Entry, q string) []fs.Entry {
	return filterEntriesAt(files, q, time.Now().Unix())
}

// filterEntriesAt is FilterEntries with the clock supplied for newer/older so
// tests can pin the reference time.
func filterEntriesAt(files []fs.Entry, q string, now int64) []fs.Entry {
	if q == "" {
		return files
	}

	var criteria []func(fs.Entry) bool
	var plain []string
	for _, token := range strings.Fields(q) {
		if pred, ok := parseCriterion(token, now); ok {
			criteria = append(criteria, pred)
			continue
		}
		plain = append(plain, strings.ToLower(token))
	}

	// No criterion token: keep the legacy whole-string substring match on q,
	// including any spaces that would otherwise have split it into tokens.
	if len(criteria) == 0 {
		needle := strings.ToLower(q)
		result := make([]fs.Entry, 0, len(files))
		for _, f := range files {
			if strings.Contains(strings.ToLower(f.Name), needle) {
				result = append(result, f)
			}
		}
		return result
	}

	result := make([]fs.Entry, 0, len(files))
	for _, f := range files {
		if !matchesAllCriteria(f, criteria) {
			continue
		}
		name := strings.ToLower(f.Name)
		matched := true
		for _, needle := range plain {
			if !strings.Contains(name, needle) {
				matched = false
				break
			}
		}
		if matched {
			result = append(result, f)
		}
	}
	return result
}

func matchesAllCriteria(f fs.Entry, criteria []func(fs.Entry) bool) bool {
	for _, pred := range criteria {
		if !pred(f) {
			return false
		}
	}
	return true
}

// parseCriterion reports whether token is a recognised criterion with a valid
// value, returning the predicate it stands for.
func parseCriterion(token string, now int64) (func(fs.Entry) bool, bool) {
	i := strings.IndexByte(token, ':')
	if i < 0 {
		return nil, false
	}
	key := strings.ToLower(token[:i])
	val := token[i+1:]

	switch key {
	case "ext":
		ext := strings.ToLower(strings.TrimPrefix(val, "."))
		if ext == "" {
			return nil, false
		}
		return func(f fs.Entry) bool {
			nameExt := strings.ToLower(strings.TrimPrefix(filepath.Ext(f.Name), "."))
			return nameExt == ext
		}, true
	case "kind":
		switch {
		case strings.EqualFold(val, "dir"):
			return func(f fs.Entry) bool { return f.IsDir }, true
		case strings.EqualFold(val, "file"):
			return func(f fs.Entry) bool { return !f.IsDir }, true
		default:
			return nil, false
		}
	case "size":
		return parseSizeCriterion(val)
	case "newer":
		days, ok := parseDays(val)
		if !ok {
			return nil, false
		}
		threshold, ok := cutoffTime(now, days)
		if !ok {
			return nil, false
		}
		return func(f fs.Entry) bool { return f.ModTime >= threshold }, true
	case "older":
		days, ok := parseDays(val)
		if !ok {
			return nil, false
		}
		threshold, ok := cutoffTime(now, days)
		if !ok {
			return nil, false
		}
		return func(f fs.Entry) bool { return f.ModTime < threshold }, true
	}
	return nil, false
}

func parseSizeCriterion(s string) (func(fs.Entry) bool, bool) {
	op := "="
	switch {
	case strings.HasPrefix(s, ">="):
		op = ">="
		s = s[2:]
	case strings.HasPrefix(s, "<="):
		op = "<="
		s = s[2:]
	case strings.HasPrefix(s, ">"):
		op = ">"
		s = s[1:]
	case strings.HasPrefix(s, "<"):
		op = "<"
		s = s[1:]
	case strings.HasPrefix(s, "="):
		op = "="
		s = s[1:]
	}
	if s == "" {
		return nil, false
	}

	mult := int64(1)
	switch s[len(s)-1] {
	case 'b', 'B':
		s = s[:len(s)-1]
	case 'k', 'K':
		mult = 1024
		s = s[:len(s)-1]
	case 'm', 'M':
		mult = 1024 * 1024
		s = s[:len(s)-1]
	case 'g', 'G':
		mult = 1024 * 1024 * 1024
		s = s[:len(s)-1]
	}
	n, ok := parseNonNegativeInt(s)
	if !ok || n > math.MaxInt64/mult {
		return nil, false
	}
	target := n * mult
	return func(f fs.Entry) bool {
		switch op {
		case ">":
			return f.Size > target
		case "<":
			return f.Size < target
		case ">=":
			return f.Size >= target
		case "<=":
			return f.Size <= target
		default:
			return f.Size == target
		}
	}, true
}

func parseDays(s string) (int64, bool) {
	if strings.HasSuffix(s, "d") || strings.HasSuffix(s, "D") {
		s = s[:len(s)-1]
	}
	return parseNonNegativeInt(s)
}

// cutoffTime is now minus days worth of seconds. A span so large that the
// subtraction would overflow is refused as a malformed value rather than
// silently wrapping to the future.
func cutoffTime(now, days int64) (int64, bool) {
	if days > math.MaxInt64/86400 {
		return 0, false
	}
	span := days * 86400
	if span > 0 && now < math.MinInt64+span {
		return 0, false
	}
	return now - span, true
}

func parseNonNegativeInt(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}
