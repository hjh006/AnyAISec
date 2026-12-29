-- Shared by the read-only service check and the isolated pg_restore probe.
-- Only use columns present since migration 001. Chunk the ordered stream to
-- bound the size of any one concatenation for large membership directories.
WITH roster AS (
    SELECT (row_number() OVER (ORDER BY w.id, m.user_id)-1) / 4096 AS part,
           w.id, m.user_id,
           json_build_array(w.id, w.slug, m.user_id, u.username, m.role)::text AS entry
    FROM plume.workspaces w
    LEFT JOIN plume.memberships m ON m.workspace_id = w.id
    LEFT JOIN plume.users u ON u.id = m.user_id
), blocks AS (
    SELECT part, sha256(convert_to(string_agg(entry, E'\n' ORDER BY id, user_id), 'UTF8')) AS digest
    FROM roster GROUP BY part
)
SELECT encode(sha256(decode($1::text, 'hex') ||
       coalesce(string_agg(digest, ''::bytea ORDER BY part), ''::bytea)), 'hex')
FROM blocks
