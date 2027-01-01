# Common part of the installers of the products. The install.sh of a product
# sets the variables below and defines the functions of its own steps; the
# build puts this file in place of the line that reads it, so that a released
# install.sh is complete.
#
#	PRODUCT, SERVICE      name of the product and of its service and program
#	SERVICE_USER          account of the service
#	REPOSITORY, ASSET     where the release bundle is, and its name
#	WANTED_VERSION        version to download, or latest
#	SYSTEM_PAGES          yes enables the system pages, only on gateOS
#	PROGRAM_SERVICE       service of the program the product configures
#	HELPER_ACTIONS        actions of the certificate helper
#	BACKUP_PATHS          further files of the backup before an update

# OpenBSD releases the products are tested on.
SUPPORTED_RELEASES="8.0"
# Public key of the release signatures; -1 is the key generation.
SIGNIFY_KEY=/etc/signify/fromix-$SERVICE-1.pub
BINARY=/usr/local/bin/$SERVICE
GATECTL=/usr/local/sbin/gatectl
CONFIG_DIR=/etc/$SERVICE
CONFIG=$CONFIG_DIR/config.yaml
CONFIG_EXAMPLE=$CONFIG_DIR/config.example.yaml
SETTINGS_DIR=$CONFIG_DIR/settings
DB_DIR=/var/db/$SERVICE
DATABASE=$DB_DIR/$SERVICE.db
WEB_CERT=$DB_DIR/webui.crt
BACKUP_NIGHTLY_DIR=/var/db/$SERVICE-backups
BACKUP_DIR=/var/backups/$SERVICE
RC_SCRIPT=/etc/rc.d/$SERVICE
NEWSYSLOG_CONF=/etc/newsyslog.conf
DOAS_CONF=/etc/doas.conf

CHROOT=${CHROOT:-no}
INTERACTIVE=no
# A subshell: a failed redirection of a special built-in would end the
# script itself when there is no controlling terminal (worker of gatectl).
if [ "$CHROOT" != yes ] && (: </dev/tty) 2>/dev/null; then
	INTERACTIVE=yes
fi

fail() {
	echo "install.sh: $*" >&2
	exit 1
}

step() {
	echo "==> $*"
}

# ask <question> <default> prints the answer, or the default without a
# terminal or on an empty answer.
ask() {
	answer=""
	if [ "$INTERACTIVE" = yes ]; then
		printf '%s [%s]: ' "$1" "$2" >/dev/tty
		read -r answer </dev/tty || answer=""
	fi
	echo "${answer:-$2}"
}

# ask_valid <question> <default> <check> asks until <check> accepts the
# answer. Without a terminal an invalid value ends the installation.
ask_valid() {
	while :; do
		value=$(ask "$1" "$2")
		if problem=$("$3" "$value"); then
			echo "$value"
			return
		fi
		[ "$INTERACTIVE" = yes ] || fail "$problem"
		echo "    $problem" >/dev/tty
	done
}

# valid_port prints a message and fails unless $1 is a port number.
valid_port() {
	case "$1" in
	"" | *[!0-9]* | ??????*) echo "\"$1\" is not a port" && return 1 ;;
	esac
	if [ "$1" -lt 1 ] || [ "$1" -gt 65535 ]; then
		echo "\"$1\" is not a port (1-65535)"
		return 1
	fi
}

# valid_address fails unless $1 is 0.0.0.0, :: or an address configured on
# one of the interfaces.
valid_address() {
	case "$1" in
	"" | *[!0-9A-Fa-f.:]*) echo "\"$1\" is not an IP address" && return 1 ;;
	0.0.0.0 | ::) return 0 ;;
	esac
	[ "$CHROOT" = yes ] && return 0
	if ! ifconfig | awk -v address="$1" '
		$1 ~ /^inet6?$/ { sub(/%.*/, "", $2); if ($2 == tolower(address)) found = 1 }
		END { exit !found }'; then
		echo "$1 is not configured on any interface"
		return 1
	fi
}

# valid_web_address fails unless every address in $1 is valid, one for each
# protocol.
valid_web_address() {
	[ -n "$1" ] || { valid_address ""; return 1; }
	for value in $1; do
		valid_address "$value" || return 1
	done
}

# valid_web_port fails if $1 is not a port or something listens on it.
valid_web_port() {
	valid_port "$1" || return 1
	[ "$CHROOT" = yes ] && return 0
	if netstat -an -p tcp | awk -v port=".$1" '
		$NF == "LISTEN" && substr($4, length($4) - length(port) + 1) == port { found = 1 }
		END { exit !found }'; then
		echo "port $1 is already in use"
		return 1
	fi
}

# web_listen_value <address> <port> prints the listen value of the web
# interface: the port alone for all interfaces, otherwise ip:port for each
# address.
web_listen_value() {
	listen=
	for value in $1; do
		case "$value" in
		0.0.0.0 | ::) echo "$2" && return ;;
		*:*) listen="$listen${listen:+ }[$value]:$2" ;;
		*) listen="$listen${listen:+ }$value:$2" ;;
		esac
	done
	echo "$listen"
}

egress_address() {
	ifconfig egress 2>/dev/null | awk '$1 == "inet" { print $2; exit }'
}

# check_platform stops on other systems, architectures and OpenBSD releases
# the product is not tested on, unless FORCE=yes.
check_platform() {
	[ "$(uname -s)" = OpenBSD ] || fail "this installer supports OpenBSD only"
	[ "$(uname -m)" = amd64 ] || fail "$PRODUCT is built for amd64 only, not $(uname -m)"
	release=$(uname -r)
	for supported in $SUPPORTED_RELEASES; do
		[ "$release" = "$supported" ] && return
	done
	if [ "${FORCE:-no}" = yes ]; then
		echo "warning: OpenBSD $release is not supported (supported: $SUPPORTED_RELEASES); FORCE=yes given" >&2
		return
	fi
	fail "OpenBSD $release is not supported (supported: $SUPPORTED_RELEASES); FORCE=yes installs anyway"
}

# download fetches the release bundle, verifies it and runs its installer.
download() {
	if [ "$WANTED_VERSION" = latest ]; then
		base=https://github.com/$REPOSITORY/releases/latest/download
	else
		base=https://github.com/$REPOSITORY/releases/download/v$WANTED_VERSION
	fi
	[ -f "$SIGNIFY_KEY" ] ||
		fail "public key $SIGNIFY_KEY missing: install it and compare its fingerprint with the one published by FROMIX"
	work=$(mktemp -d "/tmp/$SERVICE.XXXXXXXXXX")
	trap 'rm -rf "$work"' EXIT
	step "downloading $ASSET ($WANTED_VERSION)"
	ftp -V -o "$work/$ASSET.tar.gz" "$base/$ASSET.tar.gz"
	ftp -V -o "$work/SHA256.sig" "$base/SHA256.sig"
	(cd "$work" && signify -C -q -p "$SIGNIFY_KEY" -x SHA256.sig "$ASSET.tar.gz") ||
		fail "signature of $ASSET.tar.gz does not verify, nothing installed"
	tar -xzf "$work/$ASSET.tar.gz" -C "$work"
	ksh "$work/$ASSET/install.sh"
}

# backup_existing stops the service and saves its configuration, database and
# the files the installer changes, so an update can be undone.
backup_existing() {
	step "backup of the existing installation"
	was_running=no
	if [ -f "$RC_SCRIPT" ] && rcctl check "$SERVICE" >/dev/null 2>&1; then
		was_running=yes
		rcctl stop "$SERVICE"
	fi
	install -d -o root -g wheel -m 0700 "$BACKUP_DIR"
	BACKUP=$BACKUP_DIR/$SERVICE-$(date +%Y%m%d-%H%M%S).tgz
	set --
	for path in "$CONFIG_DIR" "$DB_DIR" $BACKUP_PATHS "$DOAS_CONF" "$NEWSYSLOG_CONF" "$RC_SCRIPT" "$BINARY"; do
		[ -e "$path" ] && set -- "$@" "${path#/}"
	done
	# Its name says that it is complete: gatectl restores what it finds there.
	if ! (umask 077 && tar -czf "$BACKUP.partial" -C / "$@"); then
		rm -f "$BACKUP.partial"
		[ "$was_running" = no ] || rcctl start "$SERVICE"
		fail "backup failed, nothing changed"
	fi
	mv "$BACKUP.partial" "$BACKUP"
	echo "    $BACKUP"
}

# add_user <account> <description>
add_user() {
	step "service user $1"
	if ! id "$1" >/dev/null 2>&1; then
		useradd -s /sbin/nologin -d /var/empty -L daemon -c "$2" -g =uid "$1"
	fi
}

# install_service installs the program, its rc.d script and its directories.
install_service() {
	step "$PRODUCT"
	install -o root -g bin -m 0555 "$HERE/$SERVICE" "$BINARY"
	install -o root -g bin -m 0555 "$HERE/rc.d/$SERVICE" "$RC_SCRIPT"
	install -d -o root -g "$SERVICE_USER" -m 0750 "$CONFIG_DIR"
	# settings.yaml is written by the web interface (atomic rename), so the
	# service needs a directory of its own; config.yaml stays root-owned.
	install -d -o "$SERVICE_USER" -g "$SERVICE_USER" -m 0750 "$SETTINGS_DIR"
	install -d -o "$SERVICE_USER" -g "$SERVICE_USER" -m 0750 "$DB_DIR"
	install -d -o "$SERVICE_USER" -g "$SERVICE_USER" -m 0700 "$BACKUP_NIGHTLY_DIR"
}

# install_config_example places the configuration template next to
# config.yaml. On an update it shows what changed in the template since the
# installed version; config.yaml itself is never overwritten.
install_config_example() {
	if [ "$EXISTING" = yes ]; then
		if [ ! -f "$CONFIG_EXAMPLE" ]; then
			echo "    new options are documented in $CONFIG_EXAMPLE"
		elif cmp -s "$CONFIG_EXAMPLE" "$HERE/config.example.yaml"; then
			echo "    configuration template unchanged"
		else
			echo "    changes of the configuration template (config.yaml is kept):"
			diff -u "$CONFIG_EXAMPLE" "$HERE/config.example.yaml" | sed 's/^/      /' || true
		fi
	fi
	install -o root -g "$SERVICE_USER" -m 0640 "$HERE/config.example.yaml" "$CONFIG_EXAMPLE"
}

# ask_options and set_options are the questions of a product for a new
# config.yaml and the lines it writes into the file.
ask_options() { :; }
set_options() { :; }

# write_config creates config.yaml from the template. An existing file is
# kept.
write_config() {
	step "configuration"
	install_config_example
	if [ -f "$CONFIG" ]; then
		echo "    $CONFIG exists, left unchanged"
		"$BINARY" -config "$CONFIG" -check-config
		return
	fi
	address=$(egress_address)
	web_address=$(ask_valid "Web interface: IP address (0.0.0.0 = all interfaces, 127.0.0.1 = local only)" \
		"${WEB_ADDRESS:-${address:-0.0.0.0}}" valid_web_address)
	web_port=$(ask_valid "Web interface: port" "${WEB_PORT:-8443}" valid_web_port)
	web_listen=$(web_listen_value "$web_address" "$web_port")
	ask_options
	install -o root -g "$SERVICE_USER" -m 0640 "$HERE/config.example.yaml" "$CONFIG"
	sed -i -e "s|^  listen: \"8443\"|  listen: \"$web_listen\"|" "$CONFIG"
	set_options
	# On gateOS the profile enables the system pages, which change the system
	# through gatectl (doas rule in write_doas_rules).
	if [ "$SYSTEM_PAGES" = yes ]; then
		[ -x "$GATECTL" ] || fail "$GATECTL missing, the system pages need gateOS"
		grep -Fqx 'modules: {}' "$CONFIG" || fail "unexpected modules in configuration template"
		sed -i -e "s/^modules: {}\$/modules: {system: {enabled: true}}/" "$CONFIG"
	fi
	"$BINARY" -config "$CONFIG" -check-config || fail "$CONFIG is not valid; correct it and run install.sh again"
}

# write_doas_rules calls program_doas_rules of the product.
write_doas_rules() {
	step "doas rules"
	program_doas_rules
	# Certificate helper: the product runs itself as root with fixed
	# arguments to read, create and install the TLS certificates. The keys
	# never become readable for $SERVICE_USER.
	for action in $HELPER_ACTIONS; do
		add_doas_rule "permit nopass $SERVICE_USER as root cmd $BINARY args -config $CONFIG tls $action"
	done
	# System pages: the single fixed command gatectl web; gatectl validates
	# every request itself.
	if [ "$SYSTEM_PAGES" = yes ]; then
		add_doas_rule "permit nopass $SERVICE_USER as root cmd $GATECTL args web"
		# Backup file for download, written by gatectl, readable by the
		# service only.
		install -d -o root -g "$SERVICE_USER" -m 0750 /var/db/gatectl-export
		# Files of an update uploaded in the web interface, taken by
		# gatectl before it checks them.
		install -d -o root -g "$SERVICE_USER" -m 0770 /var/db/gatectl-import
	fi
	chmod 0600 "$DOAS_CONF"
	doas -C "$DOAS_CONF" || fail "$DOAS_CONF has syntax errors"
}

add_doas_rule() {
	if ! grep -qxF "$1" "$DOAS_CONF" 2>/dev/null; then
		echo "    adding: $1"
		echo "$1" >>"$DOAS_CONF"
	fi
}

# add_newsyslog_rule <file> <owner:group> <rule> adds the rotation of a log. A
# rule the file has already is kept.
add_newsyslog_rule() {
	# The variable must not be called log, a function of awk.
	if ! awk -v file="$1" '$1 == file { found = 1 } END { exit !found }' "$NEWSYSLOG_CONF"; then
		echo "    adding: $1"
		echo "$1 $2 640 $3" >>"$NEWSYSLOG_CONF"
	fi
}

# create_admin creates the administrator account of a new installation. The
# password is asked twice; a mismatch or a too short password asks again. The
# program runs as the account of the service, which owns the database.
create_admin() {
	step "administrator account"
	if [ -f "$DATABASE" ]; then
		echo "    database exists, no account created"
		return
	fi
	set -- su -s "$BINARY" "$SERVICE_USER" -config "$CONFIG" -role admin -create-user
	if [ -n "${ADMIN_PASSWORD_HASH_FILE:-}" ]; then
		"$@" "${ADMIN_USER:-admin}" -password-hash <"$ADMIN_PASSWORD_HASH_FILE" ||
			fail "administrator account not created"
	elif [ -n "${ADMIN_PASSWORD_FILE:-}" ]; then
		"$@" "${ADMIN_USER:-admin}" <"$ADMIN_PASSWORD_FILE" || fail "administrator account not created"
	elif [ "$INTERACTIVE" != yes ]; then
		ADMIN_HINT=yes
		echo "    no terminal, no account created"
		return
	else
		admin=$(ask "Administrator account" "${ADMIN_USER:-admin}")
		attempt=1
		until "$@" "$admin" </dev/tty; do
			[ "$attempt" -lt 3 ] || fail "administrator account not created"
			attempt=$((attempt + 1))
		done
	fi
}

# run_service starts a service, or again if it runs.
run_service() {
	if rcctl check "$1" >/dev/null 2>&1; then
		rcctl restart "$1"
	else
		rcctl start "$1"
	fi
}

# start_services enables the service and its program, and calls
# start_program of the product.
start_services() {
	step "services"
	sync # a power failure now must not leave a damaged program
	rcctl enable "$PROGRAM_SERVICE" "$SERVICE"
	if [ "$CHROOT" = yes ]; then
		echo "    enabled, they start with the next boot"
		return
	fi
	start_program
	run_service "$SERVICE"
}

# summary calls product_hints of the product.
summary() {
	echo
	if [ "$EXISTING" = yes ]; then
		echo "$PRODUCT is updated. Backup of the previous installation:"
		echo "  $BACKUP"
		echo "  Undo: rcctl stop $SERVICE && tar -xzpf $BACKUP -C / && rcctl start $SERVICE"
	else
		echo "$PRODUCT is installed."
	fi
	if [ -n "${web_listen:-}" ]; then
		web_listen=${web_listen%% *} # the first of two addresses is enough
		case "$web_listen" in
		*:*) url_host=${web_listen%:*} port=${web_listen##*:} ;;
		*) url_host=$(egress_address) port=$web_listen ;;
		esac
		echo "  Web interface: https://${url_host:-<address>}:$port"
	fi
	if [ "$CHROOT" = yes ]; then
		return
	fi
	sleep 2
	if [ -f "$WEB_CERT" ]; then
		echo "  Certificate of the web interface (compare in the browser):"
		echo "    $(openssl x509 -in "$WEB_CERT" -noout -fingerprint -sha256)"
	fi
	if [ "${ADMIN_HINT:-}" = yes ]; then
		echo "  Create the administrator account:"
		echo "    su -s $BINARY $SERVICE_USER -config $CONFIG -create-user admin -role admin"
	fi
	product_hints
	if ! rcctl check ntpd >/dev/null 2>&1; then
		echo "  ntpd is not running; certificates and log times need a correct clock."
	fi
	if ! rcctl check smtpd >/dev/null 2>&1; then
		echo "  The daily e-mail summary needs smtpd: rcctl enable smtpd && rcctl start smtpd"
	fi
}

# main calls install_requirements and install_product of the product. It is
# the last line of install.sh, so that the shell has read the whole script
# before anything runs when it arrives through a pipe.
main() {
	[ "$(id -u)" -eq 0 ] || fail "must be run as root, for example: doas ksh install.sh"
	check_platform
	if [ ! -f "$HERE/$SERVICE" ] || [ ! -f "$HERE/config.example.yaml" ]; then
		download </dev/null
		return
	fi
	EXISTING=no
	if [ -f "$CONFIG" ] || [ -f "$DATABASE" ]; then
		EXISTING=yes
	fi
	install_requirements
	if [ "$EXISTING" = yes ]; then
		backup_existing
	fi
	install_product
	create_admin
	start_services
	summary
}
