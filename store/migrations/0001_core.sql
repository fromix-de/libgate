-- Tables shared by all products.

CREATE TABLE meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

-- directory marks a user of a directory service (LDAP, Active Directory): the
-- password is checked there and password_hash stays empty. roles holds one or
-- more of the fixed roles, separated by commas; the program checks the names.
CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    username      TEXT    NOT NULL UNIQUE,
    password_hash TEXT    NOT NULL,
    language      TEXT    NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    directory     INTEGER NOT NULL DEFAULT 0,
    roles         TEXT    NOT NULL DEFAULT 'viewer'
);

CREATE TABLE clients (
    id             INTEGER PRIMARY KEY,
    address        TEXT    NOT NULL UNIQUE,
    alias          TEXT    NOT NULL DEFAULT '',
    ptr            TEXT    NOT NULL DEFAULT '',
    ptr_expires_at INTEGER NOT NULL DEFAULT 0,
    created_at     INTEGER NOT NULL,
    last_seen_at   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE groups (
    id          INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL UNIQUE,
    description TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL
);

CREATE TABLE client_groups (
    client_id INTEGER NOT NULL REFERENCES clients (id) ON DELETE CASCADE,
    group_id  INTEGER NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    PRIMARY KEY (client_id, group_id)
);

CREATE INDEX client_groups_group ON client_groups (group_id);

CREATE TABLE audit_log (
    id          INTEGER PRIMARY KEY,
    ts          INTEGER NOT NULL,
    username    TEXT    NOT NULL,
    remote_addr TEXT    NOT NULL,
    action      TEXT    NOT NULL,
    details     TEXT    NOT NULL
);

CREATE INDEX audit_log_ts ON audit_log (ts);

CREATE TABLE system_events (
    id       INTEGER PRIMARY KEY,
    kind     TEXT    NOT NULL,
    detail   TEXT    NOT NULL DEFAULT '',
    hour     INTEGER NOT NULL,
    first_at INTEGER NOT NULL,
    last_at  INTEGER NOT NULL,
    count    INTEGER NOT NULL DEFAULT 1
);

CREATE UNIQUE INDEX system_events_unique ON system_events (kind, detail, hour);

CREATE INDEX system_events_last_at ON system_events (last_at);

CREATE TABLE anomaly_reactions (
    id         INTEGER PRIMARY KEY,
    indicator  TEXT    NOT NULL,
    address    TEXT    NOT NULL,
    kind       TEXT    NOT NULL CHECK (kind IN ('ack', 'mute', 'exclude')),
    note       TEXT    NOT NULL DEFAULT '',
    expires_at INTEGER NOT NULL DEFAULT 0,
    created_by TEXT    NOT NULL,
    created_at INTEGER NOT NULL
);

CREATE UNIQUE INDEX anomaly_reactions_unique ON anomaly_reactions (indicator, address, kind);

-- System accounts of administrators on gateOS: a user with a row in
-- system_access has a personal OpenBSD account with the same password and
-- the SSH public keys of ssh_keys. Products without gateOS leave both empty.
CREATE TABLE system_access (
    user_id    INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    granted_at INTEGER NOT NULL
);

CREATE TABLE ssh_keys (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    public_key TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (user_id, public_key)
);

-- Draft of settings: changes saved in the web interface that become
-- effective only when an administrator activates the draft. One draft per
-- system, shared by all administrators; an entry replaces an earlier one of
-- the same form (path and key).
CREATE TABLE draft (
    id         INTEGER PRIMARY KEY,
    path       TEXT    NOT NULL,
    key        TEXT    NOT NULL,
    page       TEXT    NOT NULL, -- page the entry was saved on
    title      TEXT    NOT NULL,
    form       TEXT    NOT NULL,
    summary    TEXT    NOT NULL,
    reauth     INTEGER NOT NULL,
    base       TEXT    NOT NULL, -- state the entry was made from, '' if the handler checks it
    author     TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (path, key)
);

-- Steps of the commissioning that the system cannot detect itself and an
-- administrator confirms, such as the rules of the firewall.
CREATE TABLE setup_confirmations (
    step         TEXT    PRIMARY KEY,
    confirmed_by TEXT    NOT NULL,
    confirmed_at INTEGER NOT NULL
);

-- Networks whose hosts are approved together, as members of groups.
CREATE TABLE networks (
    id         INTEGER PRIMARY KEY,
    prefix     TEXT    NOT NULL UNIQUE,
    name       TEXT    NOT NULL DEFAULT '',
    active     INTEGER NOT NULL DEFAULT 1, -- 0 after a temporary approval ended
    expires_at INTEGER NOT NULL DEFAULT 0, -- 0: permanent
    created_by TEXT    NOT NULL,
    created_at INTEGER NOT NULL
);

CREATE TABLE network_groups (
    network_id INTEGER NOT NULL REFERENCES networks (id) ON DELETE CASCADE,
    group_id   INTEGER NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    PRIMARY KEY (network_id, group_id)
);

CREATE INDEX network_groups_group ON network_groups (group_id);

-- Addresses of a network that its approval does not cover.
CREATE TABLE network_excluded (
    network_id INTEGER NOT NULL REFERENCES networks (id) ON DELETE CASCADE,
    address    TEXT    NOT NULL,
    PRIMARY KEY (network_id, address)
);

-- One-time codes (TOTP) of the users that have switched them on. last_step is
-- the time step of the last accepted code: every code is valid once.
CREATE TABLE second_factors (
    user_id    INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    secret     TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    last_step  INTEGER NOT NULL DEFAULT 0
);

-- Recovery codes that have not been used, as SHA-256.
CREATE TABLE recovery_codes (
    user_id INTEGER NOT NULL REFERENCES second_factors (user_id) ON DELETE CASCADE,
    hash    TEXT    NOT NULL,
    PRIMARY KEY (user_id, hash)
);
