# libgate

**The shared foundation of the FROMIX gate products, written in Go for OpenBSD.** libgate holds everything that
[patchGate](https://github.com/fromix-de/patchgate) and [syslogGate](https://github.com/fromix-de/sysloggate) have in
common, and the protocol through which they ask [gateOS](https://github.com/fromix-de/gateos) to change the system.
Every task has one implementation, so it has to be reviewed and corrected only once.

libgate is a library. To use one of the appliances, start with the product:

| Repository | Purpose |
|---|---|
| [gateOS](https://github.com/fromix-de/gateos) | Hardened appliance platform based on OpenBSD |
| [patchGate](https://github.com/fromix-de/patchgate) | Proxy that opens only approved update sources to isolated systems |
| [syslogGate](https://github.com/fromix-de/sysloggate) | Syslog gateway that accepts messages from approved senders only |

## Packages

| Area | Packages |
|---|---|
| Web interface | `webui`, `i18n`, `events`, `qr` |
| Sign-in | `directory` (Active Directory, LDAP), `totp` (one-time codes) |
| Product and service | `product`, `module`, `service`, `jobs`, `cli`, `config`, `settings` |
| Data and logs | `store` (SQLite), `ingest`, `logtail`, `backup`, `atomicfile` |
| Warnings | `alarm`, `anomaly`, `notify` |
| Reports | `report`, `systemdoc`, `pdf`, `sbom` (CycloneDX), `redact` |
| Network | `firewall`, `netset`, `dnsptr`, `cert` |
| Two nodes | `pairstate`, `sharedstate` |
| Privileges and system | `sandbox` (unveil, pledge), `doas`, `rootfile`, `certhelper`, `activate`, `gatectl` |
| Input | `validate` (allowlist validators) |

Each package describes itself in its source: `go doc github.com/fromix-de/libgate/webui`. The directory `release` holds
the scripts that build and sign the releases of the products.

## Design

- **Least privilege:** a product runs without root. Changes to the system pass through single, separately checked calls
  of `gatectl` or of a helper.
- **Strict input:** values from users, log files and DNS answers are checked against allowlists.
- **Traceable builds:** the products pin a tagged version of libgate in `go.mod`.

A product supplies a `webui.Product` (name, logo, colours in `theme.css`, navigation, templates), its texts and its
tables. The package `backup` covers the data of the application only; restoring an entire appliance is a function of
gateOS.

## Development

Before a change is released, run these checks for libgate and for every product that uses it, for the host and for
OpenBSD/amd64:

```sh
go vet ./...
go test ./...
govulncheck ./...
```

## Security

Please report vulnerabilities confidentially, see the [security policy](SECURITY.md#security-policy).

## License

[MIT](LICENSE). libgate is not affiliated with the OpenBSD project.
