package sbom

// The licenses are recorded by hand from the license files of the modules
// and the ports (PERMIT_PACKAGE), as SPDX expressions. A build with a new
// module stops until it is added here.

type origin struct{ creator, license string }

var goModules = map[string]origin{
	"github.com/Azure/go-ntlmssp":      {"https://github.com/Azure/go-ntlmssp", "MIT"},
	"github.com/dustin/go-humanize":    {"https://github.com/dustin/go-humanize", "MIT"},
	"github.com/fromix-de/gateos":      {Creator, "MIT"},
	"github.com/fromix-de/libgate":     {Creator, "MIT"},
	"github.com/go-asn1-ber/asn1-ber":  {"https://github.com/go-asn1-ber/asn1-ber", "MIT"},
	"github.com/go-ldap/ldap/v3":       {"https://github.com/go-ldap/ldap", "MIT"},
	"github.com/google/uuid":           {"https://github.com/google/uuid", "BSD-3-Clause"},
	"github.com/mattn/go-isatty":       {"https://github.com/mattn/go-isatty", "MIT"},
	"github.com/ncruces/go-strftime":   {"https://github.com/ncruces/go-strftime", "MIT"},
	"github.com/remyoudompheng/bigfft": {"https://github.com/remyoudompheng/bigfft", "BSD-3-Clause"},
	"golang.org/x/crypto":              {"https://go.dev", "BSD-3-Clause"},
	"golang.org/x/net":                 {"https://go.dev", "BSD-3-Clause"},
	"golang.org/x/sys":                 {"https://go.dev", "BSD-3-Clause"},
	"golang.org/x/term":                {"https://go.dev", "BSD-3-Clause"},
	"gopkg.in/yaml.v3":                 {"https://github.com/go-yaml/yaml", "MIT AND Apache-2.0"},
	"modernc.org/libc":                 {"https://gitlab.com/cznic/libc", "BSD-3-Clause"},
	"modernc.org/mathutil":             {"https://gitlab.com/cznic/mathutil", "BSD-3-Clause"},
	"modernc.org/memory":               {"https://gitlab.com/cznic/memory", "BSD-3-Clause"},
	"modernc.org/sqlite":               {"https://gitlab.com/cznic/sqlite", "BSD-3-Clause"},
}

type portOrigin struct{ kind, creator, license string }

var packages = map[string]portOrigin{
	"amd-firmware":      {File, "https://www.amd.com", "LicenseRef-fromix-amd-firmware"},
	"bzip2":             {Library, "https://sourceware.org/bzip2/", "bzip2-1.0.6"},
	"curl":              {Library, "https://curl.se/", "curl"},
	"dbip-country-lite": {File, "https://db-ip.com/", "CC-BY-4.0"},
	"gettext-runtime":   {Library, "https://www.gnu.org/software/gettext/", "LGPL-2.1-or-later AND GPL-3.0-or-later"},
	"glib2":             {Library, "https://www.gtk.org/", "LGPL-2.1-or-later"},
	"gmp":               {Library, "https://gmplib.org/", "LGPL-3.0-or-later OR GPL-2.0-or-later"},
	"intel-firmware":    {File, "https://www.intel.com", "LicenseRef-fromix-intel-firmware"},
	"json-c":            {Library, "https://github.com/json-c/json-c", "MIT"},
	"libdbi":            {Library, "https://libdbi.sourceforge.net/", "LGPL-2.1-or-later"},
	"libffi":            {Library, "https://sourceware.org/libffi/", "MIT"},
	"libiconv":          {Library, "https://www.gnu.org/software/libiconv/", "LGPL-2.1-or-later AND GPL-3.0-or-later"},
	"libivykis":         {Library, "https://libivykis.sourceforge.net/", "LGPL-2.1-or-later"},
	"libmaxminddb":      {Library, "https://maxmind.github.io/libmaxminddb/", "Apache-2.0"},
	"lz4":               {Library, "https://lz4.github.io/lz4/", "BSD-2-Clause AND GPL-2.0-or-later"},
	"nettle":            {Library, "https://www.lysator.liu.se/~nisse/nettle/", "LGPL-3.0-or-later OR GPL-2.0-or-later"},
	"nghttp2":           {Library, "https://nghttp2.org/", "MIT"},
	"nghttp3":           {Library, "https://nghttp2.org/nghttp3/", "MIT"},
	"ngtcp2":            {Library, "https://nghttp2.org/ngtcp2/", "MIT"},
	"pcre":              {Library, "https://www.pcre.org/", "BSD-3-Clause"},
	"pcre2":             {Library, "https://pcre2project.github.io/pcre2/", "BSD-3-Clause"},
	"py3-packaging":     {Library, "https://github.com/pypa/packaging", "Apache-2.0 OR BSD-2-Clause"},
	"python":            {Application, "https://www.python.org/", "Python-2.0"},
	"quirks":            {File, "https://www.openbsd.org", "ISC"},
	"sqlite3":           {Library, "https://www.sqlite.org/", "blessing"},
	"squid":             {Application, "https://www.squid-cache.org/", "GPL-2.0-or-later"},
	"syslog-ng":         {Application, "https://www.syslog-ng.com/", "GPL-2.0-or-later AND LGPL-2.1-or-later"},
	"tdb":               {Library, "https://tdb.samba.org/", "LGPL-3.0-or-later"},
	"updatedb":          {File, "https://www.openbsd.org", "ISC"},
	"xz":                {Library, "https://tukaani.org/xz/", "0BSD AND GPL-2.0-or-later"},
	"zstd":              {Library, "https://facebook.github.io/zstd/", "BSD-3-Clause OR GPL-2.0-only"},
}
