-- +goose Up
-- Keep the version number used by existing installations. The optional
-- application schema now lives under examples/portal/migrations.
SELECT 1;

-- +goose Down
SELECT 1;
