-- +goose Up

CREATE TABLE users (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username        TEXT NOT NULL UNIQUE,
    hashed_password TEXT NOT NULL,
    role            TEXT NOT NULL DEFAULT 'player'
                        CHECK (role IN ('player', 'author', 'admin')),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE challenges (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    title          TEXT NOT NULL,
    description    TEXT NOT NULL DEFAULT '',
    category       TEXT NOT NULL,
    difficulty     TEXT NOT NULL DEFAULT 'medium'
                       CHECK (difficulty IN ('easy', 'medium', 'hard', 'insane')),
    author_id      UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    type           TEXT NOT NULL
                       CHECK (type IN ('web_shared', 'web_private', 'pwn', 'boot2root', 'ssh')),
    image          TEXT,
    internal_port  INT,
    compose_hash   TEXT,
    resource_cpu   TEXT NOT NULL DEFAULT '0.5',
    resource_memory TEXT NOT NULL DEFAULT '256Mi',
    ttl_seconds    INT NOT NULL DEFAULT 1800,
    published      BOOLEAN NOT NULL DEFAULT FALSE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE instances (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    challenge_id  UUID NOT NULL REFERENCES challenges(id) ON DELETE RESTRICT,
    user_id       UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    phase         TEXT NOT NULL DEFAULT 'creating'
                      CHECK (phase IN ('creating', 'running', 'failed', 'terminating', 'terminated')),
    conn_type     TEXT CHECK (conn_type IN ('url', 'tcp', 'ssh')),
    conn_url      TEXT,
    conn_host     TEXT,
    conn_port     INT,
    expires_at    TIMESTAMPTZ NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 同一ユーザーが同一チャレンジのインスタンスを複数起動できないように
CREATE UNIQUE INDEX uq_instances_active
    ON instances (challenge_id, user_id)
    WHERE phase NOT IN ('terminating', 'terminated');

CREATE TABLE ssh_credentials (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    instance_id    UUID NOT NULL UNIQUE REFERENCES instances(id) ON DELETE CASCADE,
    username       TEXT NOT NULL DEFAULT 'ctf',
    hashed_password TEXT NOT NULL,
    plain_password TEXT,   -- 初回GET後にNULLにする
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE tcp_port_allocations (
    instance_id  UUID NOT NULL UNIQUE REFERENCES instances(id) ON DELETE CASCADE,
    port         INT  NOT NULL UNIQUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose Down

DROP TABLE tcp_port_allocations;
DROP TABLE ssh_credentials;
DROP INDEX uq_instances_active;
DROP TABLE instances;
DROP TABLE challenges;
DROP TABLE users;