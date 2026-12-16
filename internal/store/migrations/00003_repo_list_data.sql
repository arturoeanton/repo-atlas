-- The repo list reads a handful of fields of each latest result, but reading
-- them out of `data` decompresses the whole document (17 MB for a 160k-line
-- repo): 200 ms for 13 repos, linear in the repos. A stored generated column
-- keeps just those fields, computed once on insert (hardening, final round).

-- +goose Up
-- +goose StatementBegin
-- Deterministic on its argument (jsonb_build_object is only marked STABLE
-- because of its variadic "any" signature), so IMMUTABLE is accurate.
CREATE OR REPLACE FUNCTION repo_list_data(d jsonb) RETURNS jsonb
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT jsonb_build_object(
        'code', d->'code', 'type', d->'type', 'monorepo', d->'monorepo',
        'inventory', d->'inventory', 'findings', d->'findings', 'state_machines', d->'state_machines')
$$;
-- +goose StatementEnd
ALTER TABLE repo_results ADD COLUMN IF NOT EXISTS list_data jsonb
    GENERATED ALWAYS AS (repo_list_data(data)) STORED;

-- +goose Down
ALTER TABLE repo_results DROP COLUMN IF EXISTS list_data;
DROP FUNCTION IF EXISTS repo_list_data(jsonb);
