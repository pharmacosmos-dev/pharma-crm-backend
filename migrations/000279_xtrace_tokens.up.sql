CREATE TABLE IF NOT EXISTS xtrace_tokens(
    "id" UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    "api_key" TEXT NOT NULL,
    "created_at" TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);
