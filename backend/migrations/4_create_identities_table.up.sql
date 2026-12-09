CREATE TABLE IF NOT EXISTS identities (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider VARCHAR(50) NOT NULL,
    external_user_id VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ
);

-- Mỗi external id của một platform chỉ map tới một internal user đang active.
CREATE UNIQUE INDEX IF NOT EXISTS idx_identities_provider_external_active
ON identities (provider, external_user_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_identities_user_id
ON identities (user_id) WHERE deleted_at IS NULL;
