-- +migrate no-transaction
-- atlas:txmode none
-- Enable pg_trgm and add B-tree + GIN trigram search indexes for Mentions
-- lookup (GetMentions) and User substring search (GetImpersonateUser).

CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- Supports GetMentions platform filter and ORDER BY "name" ASC.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "Mentions_platform_name_idx"
    ON "Mentions" ("platform", "name");

-- Supports GetMentions case-insensitive substring filters ("name" ILIKE / "username" ILIKE).
CREATE INDEX CONCURRENTLY IF NOT EXISTS "Mentions_name_trgm_idx"
    ON "Mentions" USING gin ("name" gin_trgm_ops);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "Mentions_username_trgm_idx"
    ON "Mentions" USING gin ("username" gin_trgm_ops);

-- Supports GetImpersonateUser ContainsFold filters on User.name and User.email.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "User_name_trgm_idx"
    ON "User" USING gin ("name" gin_trgm_ops);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "User_email_trgm_idx"
    ON "User" USING gin ("email" gin_trgm_ops);
