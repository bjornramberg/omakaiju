package fs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// maxSearchFileSize bounds the files content search will read.
//
// It matches the scale of the preview and head readers: a file larger than
// this is not read into memory to look for a substring. It is a variable so a
// test can lower it; nothing else changes it.
var maxSearchFileSize = 1 << 20

// maxSearchMatches bounds how many matches SearchContent returns. A common
// word in a large tree can match thousands of files, and the overlay only
// draws a window of them; stopping at the cap keeps the result list bounded
// and reports that more may exist through SearchStats.Truncated. It is a
// variable so a test can lower it.
var maxSearchMatches = 500

// binarySniffSize is how many leading bytes are checked for a NUL byte. A NUL
// in this window marks the file binary and it is skipped. The window is one
// read so a binary file costs one short read before being rejected.
const binarySniffSize = 8 * 1024

// searchChunkSize is how much of a file is read per iteration after the
// initial sniff, so cancellation checks run between chunks instead of only
// once per file.
const searchChunkSize = 32 * 1024

// ContentMatch is one file whose content contains the search query. Path is
// relative to the root SearchContent walked, so the overlay can show it without
// the shared root prefix and join it back with the root when jumping. Only the
// path is reported: the preview does not show line numbers, so a line number
// would not land anywhere the user can see.
type ContentMatch struct {
	Path string
}

// SearchStats reports what a content search covered.
//
// Scanned counts the regular files examined (up to the walk limit), including
// files skipped after they were seen. Skipped counts files that could not be
// searched: unreadable, binary (a NUL byte in the first 8 KiB), or larger than
// maxSearchFileSize. Truncated reports that the walk hit walkLimit or the
// match cap hit maxSearchMatches, so the results may not be the whole tree.
type SearchStats struct {
	Scanned   int
	Skipped   int
	Truncated bool
}

// searchScan is the outcome of examining one file.
type searchScan int

const (
	searchNoMatch searchScan = iota
	searchMatched
	searchSkipped
)

// SearchContent walks root recursively and returns the regular files whose
// text content contains query, case-insensitively.
//
// The match is a plain substring on the lowered file text: no regex, no word
// boundaries. Only regular files are read; symlinks are not followed (the
// walk uses filepath.WalkDir, which does not descend into symlinked
// directories), and special files such as FIFOs are refused by the
// non-blocking open. Files larger than maxSearchFileSize and files with a NUL
// byte in their first 8 KiB are skipped and counted, as is any file that
// cannot be read; none of those stops the search.
//
// The walk is bounded by WalkDirCtx's walkLimit and the result by
// maxSearchMatches; either bound sets SearchStats.Truncated. Cancellation is
// checked between entries, files and chunks, and a cancelled search returns
// ctx.Err() with no partial results. An empty query matches nothing.
func SearchContent(ctx context.Context, root, query string) ([]ContentMatch, SearchStats, error) {
	var stats SearchStats
	if err := ctx.Err(); err != nil {
		return nil, stats, err
	}
	needle := strings.ToLower(query)
	if needle == "" {
		return nil, stats, nil
	}

	walk, err := WalkDirCtx(root, ctx)
	if err != nil {
		return nil, stats, err
	}
	stats.Truncated = walk.Truncated

	var matches []ContentMatch
	for _, path := range walk.Files {
		if err := ctx.Err(); err != nil {
			return nil, stats, err
		}
		info, err := os.Lstat(path)
		if err != nil {
			// An entry that vanished or cannot be statted is not known to be
			// a regular file, but it is one more file the search could not
			// cover, so count it as skipped rather than failing the run.
			stats.Skipped++
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		stats.Scanned++
		result, err := scanSearchFile(ctx, path, info.Size(), needle)
		if err != nil {
			return nil, stats, err
		}
		if result == searchSkipped {
			stats.Skipped++
			continue
		}
		if result != searchMatched {
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}
		matches = append(matches, ContentMatch{Path: rel})
		if len(matches) >= maxSearchMatches {
			stats.Truncated = true
			break
		}
	}
	return matches, stats, nil
}

// scanSearchFile reads path in bounded chunks and reports whether its lowered
// text contains needle. It returns a context error only when ctx is cancelled;
// every filesystem failure is a skip so one unreadable file never ends the
// search.
func scanSearchFile(ctx context.Context, path string, size int64, needle string) (searchScan, error) {
	limit := int64(maxSearchFileSize)
	if size > limit {
		return searchSkipped, nil
	}
	if err := ctx.Err(); err != nil {
		return searchSkipped, err
	}
	// The non-blocking open refuses a FIFO or device swapped in after the
	// Lstat, matching the preview and head readers.
	f, err := openRegularNonBlocking(path, "read")
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return searchSkipped, ctxErr
		}
		return searchSkipped, nil
	}
	defer f.Close()

	first := make([]byte, binarySniffSize)
	n, err := io.ReadFull(f, first)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return searchSkipped, ctxErr
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return searchSkipped, nil
	}
	sample := first[:n]
	if bytes.IndexByte(sample, 0) >= 0 {
		return searchSkipped, nil
	}

	capacity := int(size)
	if int64(capacity) > limit {
		capacity = int(limit)
	}
	if capacity < n {
		capacity = n
	}
	data := make([]byte, 0, capacity)
	data = append(data, sample...)
	if int64(len(data)) > limit {
		return searchSkipped, nil
	}

	chunk := make([]byte, searchChunkSize)
	for {
		if err := ctx.Err(); err != nil {
			return searchSkipped, err
		}
		n, rerr := f.Read(chunk)
		if err := ctx.Err(); err != nil {
			return searchSkipped, err
		}
		if n > 0 {
			if int64(len(data))+int64(n) > limit {
				// The file grew past the cap after its first stat: skip it
				// rather than read an unbounded amount.
				return searchSkipped, nil
			}
			data = append(data, chunk[:n]...)
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return searchSkipped, nil
		}
		if n == 0 {
			break
		}
	}

	if strings.Contains(strings.ToLower(string(data)), needle) {
		return searchMatched, nil
	}
	return searchNoMatch, nil
}
