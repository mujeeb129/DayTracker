-- 0001_init.sql — core schema for daytrack
-- Weekday convention throughout: 0 = Sunday .. 6 = Saturday (matches Go's time.Weekday).

CREATE TABLE users (
    id            BIGSERIAL PRIMARY KEY,
    username      TEXT        NOT NULL UNIQUE,
    password_hash TEXT        NOT NULL,
    timezone      TEXT        NOT NULL DEFAULT 'UTC',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE settings (
    user_id BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    key     TEXT   NOT NULL,
    value   JSONB  NOT NULL,
    PRIMARY KEY (user_id, key)
);

CREATE TABLE categories (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       TEXT        NOT NULL,
    color      TEXT        NOT NULL DEFAULT '#6366f1',
    archived   BOOLEAN     NOT NULL DEFAULT FALSE,
    position   INT         NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, name)
);

-- A template is a named weekly plan. At most one is active per user; the active
-- one is what each new day gets generated from.
CREATE TABLE templates (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       TEXT        NOT NULL,
    is_active  BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, name)
);

CREATE UNIQUE INDEX templates_one_active_per_user
    ON templates (user_id) WHERE is_active;

CREATE TABLE template_blocks (
    id               BIGSERIAL PRIMARY KEY,
    template_id      BIGINT      NOT NULL REFERENCES templates (id) ON DELETE CASCADE,
    category_id      BIGINT      REFERENCES categories (id) ON DELETE SET NULL,
    title            TEXT        NOT NULL,
    description      TEXT        NOT NULL DEFAULT '',
    start_time       TIME        NOT NULL,
    end_time         TIME        NOT NULL,
    -- Days this block repeats on. 0 = Sunday .. 6 = Saturday.
    days             SMALLINT[]  NOT NULL,
    tags             TEXT[]      NOT NULL DEFAULT '{}',
    -- Optional blocks still get tracked but do not drag the completion rate down.
    is_required      BOOLEAN     NOT NULL DEFAULT TRUE,
    remind_at_start  BOOLEAN     NOT NULL DEFAULT TRUE,
    remind_if_missed BOOLEAN     NOT NULL DEFAULT TRUE,
    position         INT         NOT NULL DEFAULT 0,
    active           BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- end_time < start_time is allowed and means the block wraps past midnight.
    CONSTRAINT template_blocks_nonzero_len CHECK (end_time <> start_time),
    CONSTRAINT template_blocks_days_bounds CHECK (
        array_length(days, 1) BETWEEN 1 AND 7
        AND days <@ ARRAY[0, 1, 2, 3, 4, 5, 6]::SMALLINT[]
    )
);

CREATE INDEX template_blocks_template_idx ON template_blocks (template_id);

-- One row per day the user has actually opened / had generated.
CREATE TABLE days (
    id           BIGSERIAL PRIMARY KEY,
    user_id      BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    day          DATE   NOT NULL,
    template_id  BIGINT REFERENCES templates (id) ON DELETE SET NULL,
    generated_at TIMESTAMPTZ,
    note         TEXT   NOT NULL DEFAULT '',
    mood         SMALLINT CHECK (mood BETWEEN 1 AND 5),
    energy       SMALLINT CHECK (energy BETWEEN 1 AND 5),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, day)
);

-- The trackable unit. Generated from a template block, or added ad hoc.
CREATE TABLE entries (
    id                BIGSERIAL PRIMARY KEY,
    user_id           BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    day               DATE        NOT NULL,
    template_block_id BIGINT      REFERENCES template_blocks (id) ON DELETE SET NULL,
    category_id       BIGINT      REFERENCES categories (id) ON DELETE SET NULL,
    title             TEXT        NOT NULL,
    description       TEXT        NOT NULL DEFAULT '',
    start_time        TIME        NOT NULL,
    end_time          TIME        NOT NULL,
    planned_minutes   INT         NOT NULL,
    status            TEXT        NOT NULL DEFAULT 'pending',
    completed_at      TIMESTAMPTZ,
    actual_minutes    INT,
    mood              SMALLINT CHECK (mood BETWEEN 1 AND 5),
    energy            SMALLINT CHECK (energy BETWEEN 1 AND 5),
    note              TEXT        NOT NULL DEFAULT '',
    tags              TEXT[]      NOT NULL DEFAULT '{}',
    is_required       BOOLEAN     NOT NULL DEFAULT TRUE,
    remind_at_start   BOOLEAN     NOT NULL DEFAULT TRUE,
    remind_if_missed  BOOLEAN     NOT NULL DEFAULT TRUE,
    position          INT         NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT entries_status_valid CHECK (
        status IN ('pending', 'done', 'partial', 'skipped', 'missed')
    ),
    CONSTRAINT entries_actual_minutes_sane CHECK (
        actual_minutes IS NULL OR (actual_minutes >= 0 AND actual_minutes <= 1440)
    )
);

CREATE INDEX entries_user_day_idx ON entries (user_id, day);
CREATE INDEX entries_user_status_idx ON entries (user_id, status);
CREATE INDEX entries_category_idx ON entries (category_id);
CREATE INDEX entries_tags_idx ON entries USING GIN (tags);

-- One generated entry per (day, block): makes generation idempotent.
CREATE UNIQUE INDEX entries_block_per_day_uniq
    ON entries (user_id, day, template_block_id)
    WHERE template_block_id IS NOT NULL;

-- Every notification the scheduler attempts, so nothing fires twice.
CREATE TABLE notifications (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    entry_id   BIGINT      REFERENCES entries (id) ON DELETE CASCADE,
    day        DATE        NOT NULL,
    kind       TEXT        NOT NULL,
    dedupe_key TEXT        NOT NULL,
    title      TEXT        NOT NULL DEFAULT '',
    body       TEXT        NOT NULL DEFAULT '',
    ok         BOOLEAN     NOT NULL DEFAULT FALSE,
    detail     TEXT        NOT NULL DEFAULT '',
    sent_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, dedupe_key)
);

CREATE INDEX notifications_user_sent_idx ON notifications (user_id, sent_at DESC);
