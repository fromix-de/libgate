package webui

import (
	"maps"
	"net/http"
	"net/url"
	"strconv"
)

// ListURL returns path with the filter values and page when it is above one.
func ListURL(path string, values url.Values, page int) string {
	if page > 1 {
		values = maps.Clone(values)
		values.Set("page", strconv.Itoa(page))
	}
	if len(values) == 0 {
		return path
	}
	return path + "?" + values.Encode()
}

// Pager describes one page of a table. The template "pagelinks" shows it.
type Pager struct {
	Pages int
	// First and Last are the numbers of the rows of the page, counted from
	// one, and Matching is the number of all rows.
	First, Last, Matching int
	// Self is the address of the page, Prev and Next are those of its
	// neighbours, empty without one.
	Self, Prev, Next string
}

// Paginate returns the rows of the page that the request names, at most size.
// A page beyond the last one is the last one. link returns the address of a
// page.
func Paginate[T any](r *http.Request, rows []T, size int, link func(page int) string) ([]T, Pager) {
	size = max(size, 1)
	pager := Pager{Pages: max((len(rows)+size-1)/size, 1), Matching: len(rows)}
	page, _ := strconv.Atoi(r.URL.Query().Get("page")) // not a number: the first
	page = min(max(page, 1), pager.Pages)
	start := (page - 1) * size
	end := min(start+size, len(rows))
	if len(rows) > 0 {
		pager.First, pager.Last = start+1, end
	}
	pager.Self = link(page)
	if page > 1 {
		pager.Prev = link(page - 1)
	}
	if page < pager.Pages {
		pager.Next = link(page + 1)
	}
	return rows[start:end], pager
}

// BarPart is one segment of a horizontal bar drawn in a 1000 wide viewBox.
type BarPart struct {
	Class string
	Count int
	X, W  float64
}

// barWidth is the width of the viewBox the bars are drawn in.
const barWidth = 1000

// Bar splits barWidth by the counts, with a gap between the parts. Parts
// without a count are left out; a part that has one is at least 4 wide.
func Bar(classes []string, counts []int) []BarPart {
	const gap, least = 4.0, 4.0
	total := 0
	for _, count := range counts {
		total += count
	}
	if total == 0 {
		return nil
	}
	var parts []BarPart
	for i, count := range counts {
		if count > 0 {
			parts = append(parts, BarPart{Class: classes[i], Count: count})
		}
	}
	space := barWidth - gap*float64(len(parts)-1)
	for i := range parts {
		parts[i].W = max(least, space*float64(parts[i].Count)/float64(total))
	}
	// Give the space the smallest parts took to the largest part.
	used := 0.0
	largest := 0
	for i := range parts {
		used += parts[i].W
		if parts[i].W > parts[largest].W {
			largest = i
		}
	}
	parts[largest].W -= used - space
	x := 0.0
	for i := range parts {
		parts[i].X = x
		x += parts[i].W + gap
	}
	return parts
}
