# libgate

Shared Go packages for gateOS, patchGate and syslogGate. Import packages below
`github.com/fromix-de/libgate`. Releases of the products pin a tagged version.
Before a change is released, run `go vet`, `go test` and `govulncheck` for
libgate and for every product that uses it, for the host and for
OpenBSD/amd64.

A product supplies a `webui.Product` (name, logo, colours in `theme.css`,
navigation, templates), its texts and its tables.

The backup package exports application data only. It cannot restore an
entire appliance; that is a function of gateOS.

libgate is not affiliated with the OpenBSD project. License: [MIT](LICENSE).
