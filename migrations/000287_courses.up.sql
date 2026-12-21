-- Обучение → Курсы: kurs → modul (ixtiyoriy) → dars → test savollari → variantlar.
-- Fayllar (muqova, video, taqdimot, materiallar) POST /v1/upload/file orqali
-- yuklanadi, bu yerda faqat ularning url/name/size qiymatlari saqlanadi.

CREATE TABLE IF NOT EXISTS "courses" (
    "id"           UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    "title"        VARCHAR(255) NOT NULL,
    "description"  TEXT NOT NULL DEFAULT '',
    "category"     VARCHAR(255) NOT NULL DEFAULT '',
    "sort_order"   INTEGER NOT NULL DEFAULT 0,
    "cover_url"    TEXT,
    "is_published" BOOLEAN NOT NULL DEFAULT FALSE,
    "created_at"   TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    "updated_at"   TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_courses_sort ON courses (sort_order, created_at);

CREATE TABLE IF NOT EXISTS "course_modules" (
    "id"         UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    "course_id"  UUID NOT NULL REFERENCES courses (id) ON DELETE CASCADE,
    "title"      VARCHAR(255) NOT NULL,
    "sort_order" INTEGER NOT NULL DEFAULT 0,
    "created_at" TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    "updated_at" TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_course_modules_course_id ON course_modules (course_id);

-- module_id NULL — dars modulsiz. Modul o'chirilganda servis darslarini
-- modulsiz guruh oxiriga ko'chiradi; ON DELETE SET NULL faqat himoya qatlami.
-- sort_order — guruh (course_id + module_id) ichidagi tartib.
CREATE TABLE IF NOT EXISTS "lessons" (
    "id"             UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    "course_id"      UUID NOT NULL REFERENCES courses (id) ON DELETE CASCADE,
    "module_id"      UUID REFERENCES course_modules (id) ON DELETE SET NULL,
    "title"          VARCHAR(255) NOT NULL,
    "description"    TEXT NOT NULL DEFAULT '',
    "passing_score"  INTEGER NOT NULL DEFAULT 70 CHECK (passing_score BETWEEN 0 AND 100),
    "is_required"    BOOLEAN NOT NULL DEFAULT TRUE,
    "content_blocks" JSONB NOT NULL DEFAULT '[]',
    "video"          JSONB,
    "presentation"   JSONB,
    "materials"      JSONB NOT NULL DEFAULT '[]',
    "text_content"   TEXT NOT NULL DEFAULT '',
    "sort_order"     INTEGER NOT NULL DEFAULT 0,
    "created_at"     TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    "updated_at"     TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_lessons_course_module ON lessons (course_id, module_id, sort_order);
CREATE INDEX IF NOT EXISTS idx_lessons_module_id ON lessons (module_id);

CREATE TABLE IF NOT EXISTS "lesson_questions" (
    "id"         UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    "lesson_id"  UUID NOT NULL REFERENCES lessons (id) ON DELETE CASCADE,
    "text"       TEXT NOT NULL,
    "sort_order" INTEGER NOT NULL DEFAULT 0,
    "created_at" TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    "updated_at" TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_lesson_questions_lesson_id ON lesson_questions (lesson_id, sort_order);

CREATE TABLE IF NOT EXISTS "lesson_question_options" (
    "id"          UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    "question_id" UUID NOT NULL REFERENCES lesson_questions (id) ON DELETE CASCADE,
    "text"        TEXT NOT NULL,
    "is_correct"  BOOLEAN NOT NULL DEFAULT FALSE,
    "sort_order"  INTEGER NOT NULL DEFAULT 0,
    "created_at"  TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    "updated_at"  TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_lesson_question_options_question_id ON lesson_question_options (question_id, sort_order);
