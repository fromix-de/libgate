#!/bin/ksh
#
# Signs a release on the offline OpenBSD signing host: that of a product, or
# the update package (out/package) or installation image (out/release) of
# gateOS. The secret key never leaves that host. Usage, in the release
# directory:
#
#	ksh sign-release.ksh /path/to/fromix-gateos-1.sec
#
# Only files that match the checksum list SHA256 of the build are signed.
# Publish SHA256.sig next to them.

set -eu

[ $# -eq 1 ] || { echo "usage: ksh sign-release.ksh SECRET_KEY" >&2; exit 2; }
[ -s SHA256 ] && [ ! -L SHA256 ] || { echo "SHA256 missing" >&2; exit 1; }
[ ! -e SHA256.sig ] || { echo "SHA256.sig exists, refusing to overwrite" >&2; exit 1; }
sha256 -c SHA256 || { echo "SHA256 does not match the files, release changed after the build" >&2; exit 1; }
signify -S -e -s "$1" -m SHA256 -x SHA256.sig
signify -C -p "${1%.sec}.pub" -x SHA256.sig
echo "signed: SHA256.sig"
