-- +goose Up
ALTER TABLE challenges
    ADD COLUMN runtime_class TEXT NOT NULL DEFAULT ''
        CHECK (runtime_class IN ('', 'gvisor', 'runc', 'kata'));

ALTER TABLE instances
    ADD COLUMN terminating_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE instances DROP COLUMN terminating_at;
ALTER TABLE challenges DROP COLUMN runtime_class;
