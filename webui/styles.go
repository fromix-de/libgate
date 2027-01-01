package webui

// Stylesheet returns app.css, for the check of a product's colours
// (package themetest).
func Stylesheet() (string, error) {
	content, err := staticFiles.ReadFile("static/app.css")
	return string(content), err
}
