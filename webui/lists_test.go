package webui

import (
	"math"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
)

func TestBarSplitsWidthWithGaps(t *testing.T) {
	parts := Bar([]string{"a", "b", "c"}, []int{2, 0, 998})
	if len(parts) != 2 || parts[0].Class != "a" || parts[1].Class != "c" {
		t.Fatalf("parts = %+v", parts)
	}
	if parts[0].W < 4 {
		t.Errorf("small part narrower than 4: %v", parts[0].W)
	}
	end := parts[1].X + parts[1].W
	if math.Abs(end-barWidth) > 0.001 || math.Abs(parts[1].X-(parts[0].W+4)) > 0.001 {
		t.Errorf("parts do not fill the bar: %+v", parts)
	}
	if Bar([]string{"a"}, []int{0}) != nil {
		t.Error("empty bar has parts")
	}
}

func TestPaginateClampsThePage(t *testing.T) {
	link := func(page int) string { return ListURL("/list", url.Values{"q": {"a"}}, page) }
	for _, test := range []struct {
		page string
		size int
		rows []int
		want Pager
	}{
		{"", 2, []int{1, 2}, Pager{Pages: 3, First: 1, Last: 2, Matching: 5, Self: "/list?q=a", Next: "/list?page=2&q=a"}},
		{"2", 2, []int{3, 4}, Pager{Pages: 3, First: 3, Last: 4, Matching: 5, Self: "/list?page=2&q=a", Prev: "/list?q=a", Next: "/list?page=3&q=a"}},
		{"9", 2, []int{5}, Pager{Pages: 3, First: 5, Last: 5, Matching: 5, Self: "/list?page=3&q=a", Prev: "/list?page=2&q=a"}},
		{"-1", 0, []int{1}, Pager{Pages: 5, First: 1, Last: 1, Matching: 5, Self: "/list?q=a", Next: "/list?page=2&q=a"}},
	} {
		rows, pager := Paginate(httptest.NewRequest("GET", "/list?page="+test.page, nil), []int{1, 2, 3, 4, 5}, test.size, link)
		if !slices.Equal(rows, test.rows) || pager != test.want {
			t.Errorf("page %q = %v %+v, want %v %+v", test.page, rows, pager, test.rows, test.want)
		}
	}
	if rows, pager := Paginate(httptest.NewRequest("GET", "/list?page=x", nil), []int(nil), 10, link); len(rows) != 0 || pager != (Pager{Pages: 1, Self: "/list?q=a"}) {
		t.Errorf("empty = %v %+v", rows, pager)
	}
}
