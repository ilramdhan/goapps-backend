-- KYP (Know Your Product) tables (K002, KD-01..KD-03, KD-08). Independent of cost_route_* (PRD K1).
-- Master data: process type (+ parameter template), classification, material type.
-- Document: head -> revision -> material / step -> step input / machine / param.
-- Codes are upper-case and immutable (pattern of kyp_master.proto); delete of master rows is soft.

-- =============================================================================
-- MASTER DATA
-- =============================================================================

CREATE TABLE IF NOT EXISTS kyp_process_type (
    process_type_id BIGSERIAL    PRIMARY KEY,
    code            VARCHAR(30)  NOT NULL,
    name            VARCHAR(100) NOT NULL,
    sort_order      INT          NOT NULL DEFAULT 0,
    is_active       BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by      VARCHAR(100) NOT NULL DEFAULT 'system',
    updated_at      TIMESTAMPTZ,
    updated_by      VARCHAR(100),
    CONSTRAINT uq_kyp_process_type_code UNIQUE (code),
    CONSTRAINT chk_kyp_process_type_code CHECK (code ~ '^[A-Z][A-Z0-9_ -]*$'),
    CONSTRAINT chk_kyp_process_type_sort CHECK (sort_order BETWEEN 0 AND 10000)
);

-- Parameter template of a process type: pre-fills the parameter rows of a step.
CREATE TABLE IF NOT EXISTS kyp_process_type_param (
    param_id        BIGSERIAL    PRIMARY KEY,
    process_type_id BIGINT       NOT NULL REFERENCES kyp_process_type (process_type_id) ON DELETE CASCADE,
    label           VARCHAR(100) NOT NULL,
    unit            VARCHAR(30)  NOT NULL DEFAULT '',
    sort_order      INT          NOT NULL DEFAULT 0,
    CONSTRAINT chk_kyp_process_type_param_sort CHECK (sort_order BETWEEN 0 AND 10000)
);
CREATE INDEX IF NOT EXISTS idx_kyp_process_type_param_type ON kyp_process_type_param (process_type_id, sort_order);

CREATE TABLE IF NOT EXISTS kyp_classification (
    classification_id BIGSERIAL    PRIMARY KEY,
    code              VARCHAR(30)  NOT NULL,
    name              VARCHAR(100) NOT NULL,
    sort_order        INT          NOT NULL DEFAULT 0,
    is_active         BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by        VARCHAR(100) NOT NULL DEFAULT 'system',
    updated_at        TIMESTAMPTZ,
    updated_by        VARCHAR(100),
    CONSTRAINT uq_kyp_classification_code UNIQUE (code),
    CONSTRAINT chk_kyp_classification_code CHECK (code ~ '^[A-Z][A-Z0-9_ -]*$'),
    CONSTRAINT chk_kyp_classification_sort CHECK (sort_order BETWEEN 0 AND 10000)
);

CREATE TABLE IF NOT EXISTS kyp_material_type (
    material_type_id BIGSERIAL    PRIMARY KEY,
    code             VARCHAR(30)  NOT NULL,
    name             VARCHAR(100) NOT NULL,
    sort_order       INT          NOT NULL DEFAULT 0,
    is_active        BOOLEAN      NOT NULL DEFAULT TRUE,
    -- Material attribute fields the editor shows for this type (KypMaterialType.relevant_fields).
    relevant_fields  TEXT[]       NOT NULL DEFAULT '{}',
    created_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by       VARCHAR(100) NOT NULL DEFAULT 'system',
    updated_at       TIMESTAMPTZ,
    updated_by       VARCHAR(100),
    CONSTRAINT uq_kyp_material_type_code UNIQUE (code),
    CONSTRAINT chk_kyp_material_type_code CHECK (code ~ '^[A-Z][A-Z0-9_ -]*$'),
    CONSTRAINT chk_kyp_material_type_sort CHECK (sort_order BETWEEN 0 AND 10000),
    CONSTRAINT chk_kyp_material_type_fields CHECK (relevant_fields <@ ARRAY[
        'SUITABLE_LINE', 'DENIER', 'FILAMENT', 'LUSTER', 'CROSS_SECTION', 'SHADE_NAME', 'TRIAL_CODE', 'ITEM_CODE']::TEXT[])
);

-- =============================================================================
-- DOCUMENT: HEAD + REVISION (KD-02, KD-03)
-- =============================================================================

CREATE TABLE IF NOT EXISTS kyp_head (
    kyp_id                 BIGSERIAL    PRIMARY KEY,
    name                   VARCHAR(100) NOT NULL,
    -- KYP this one was duplicated from (PRD F2.4). The source may be deleted later.
    duplicated_from_kyp_id BIGINT       REFERENCES kyp_head (kyp_id) ON DELETE SET NULL,
    duplicate_note         VARCHAR(500),
    created_at             TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by             VARCHAR(100) NOT NULL DEFAULT 'system',
    updated_at             TIMESTAMPTZ,
    updated_by             VARCHAR(100),
    CONSTRAINT chk_kyp_head_name CHECK (btrim(name) <> ''),
    CONSTRAINT chk_kyp_head_dup_self CHECK (duplicated_from_kyp_id IS DISTINCT FROM kyp_id)
);
-- HELIOS-1 and helios-1 are the same KYP name (PRD K3).
CREATE UNIQUE INDEX IF NOT EXISTS uq_kyp_head_name ON kyp_head (lower(name));
CREATE INDEX IF NOT EXISTS idx_kyp_head_dup_from ON kyp_head (duplicated_from_kyp_id) WHERE duplicated_from_kyp_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS kyp_revision (
    revision_id          BIGSERIAL     PRIMARY KEY,
    kyp_id               BIGINT        NOT NULL REFERENCES kyp_head (kyp_id) ON DELETE CASCADE,
    rev_no               INT           NOT NULL,
    status               VARCHAR(12)   NOT NULL DEFAULT 'DRAFT',
    -- Header (PRD section 4). classification_code is immutable-code FK to the master.
    classification_code  VARCHAR(30)   REFERENCES kyp_classification (code),
    development_date     DATE,
    product_description  VARCHAR(200)  NOT NULL DEFAULT '',
    -- Free text, printed where the PDF shows it (PRD K7). NULL = not given.
    product_desc_display VARCHAR(200),
    sr_no                VARCHAR(100),
    -- Customer: master code + name snapshot, or typed text with NULL code (KD-08). No FK: snapshot.
    customer_code        VARCHAR(50),
    customer_name        VARCHAR(200),
    notes                TEXT          NOT NULL DEFAULT '',
    -- Packing / final node.
    final_description    VARCHAR(200)  NOT NULL DEFAULT '',
    packing_weight_kg    NUMERIC(9, 3),
    packing_pos_x        DOUBLE PRECISION,
    packing_pos_y        DOUBLE PRECISION,
    released_at          TIMESTAMPTZ,
    released_by          VARCHAR(100),
    created_at           TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    created_by           VARCHAR(100)  NOT NULL DEFAULT 'system',
    updated_at           TIMESTAMPTZ,
    updated_by           VARCHAR(100),
    CONSTRAINT uq_kyp_revision_no UNIQUE (kyp_id, rev_no),
    CONSTRAINT chk_kyp_revision_rev_no CHECK (rev_no >= 0),
    CONSTRAINT chk_kyp_revision_status CHECK (status IN ('DRAFT', 'RELEASED', 'SUPERSEDED')),
    -- A DRAFT has not been released; RELEASED/SUPERSEDED always carry the release time.
    CONSTRAINT chk_kyp_revision_released CHECK ((status = 'DRAFT') = (released_at IS NULL)),
    CONSTRAINT chk_kyp_revision_notes CHECK (char_length(notes) <= 2000),
    CONSTRAINT chk_kyp_revision_weight CHECK (packing_weight_kg IS NULL OR packing_weight_kg >= 0)
);
-- At most one DRAFT per KYP (KD-03).
CREATE UNIQUE INDEX IF NOT EXISTS uq_kyp_revision_one_draft ON kyp_revision (kyp_id) WHERE status = 'DRAFT';
-- At most one RELEASED (the current one) per KYP: release supersedes the previous one in the same transaction.
CREATE UNIQUE INDEX IF NOT EXISTS uq_kyp_revision_one_released ON kyp_revision (kyp_id) WHERE status = 'RELEASED';
CREATE INDEX IF NOT EXISTS idx_kyp_revision_class ON kyp_revision (classification_code) WHERE classification_code IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_kyp_revision_customer ON kyp_revision (customer_code) WHERE customer_code IS NOT NULL;

-- =============================================================================
-- DOCUMENT: MATERIALS, STEPS, INPUTS
-- =============================================================================

CREATE TABLE IF NOT EXISTS kyp_material (
    material_id        BIGSERIAL    PRIMARY KEY,
    revision_id        BIGINT       NOT NULL REFERENCES kyp_revision (revision_id) ON DELETE CASCADE,
    -- Client-chosen key, unique per revision; step inputs refer to it.
    ref_key            VARCHAR(30)  NOT NULL,
    group_no           INT          NOT NULL,
    material_type_code VARCHAR(30)  NOT NULL REFERENCES kyp_material_type (code),
    suitable_line      VARCHAR(100) NOT NULL DEFAULT '',
    denier             INT          NOT NULL DEFAULT 0,
    filament           INT          NOT NULL DEFAULT 0,
    luster             VARCHAR(100) NOT NULL DEFAULT '',
    shade_name         VARCHAR(100) NOT NULL DEFAULT '',
    cross_section      VARCHAR(100) NOT NULL DEFAULT '',
    trial_code         VARCHAR(50)  NOT NULL DEFAULT '',
    item_code          VARCHAR(50)  NOT NULL DEFAULT '',
    sort_order         INT          NOT NULL DEFAULT 0,
    position_x         DOUBLE PRECISION,
    position_y         DOUBLE PRECISION,
    CONSTRAINT uq_kyp_material_ref UNIQUE (revision_id, ref_key),
    -- Target of the composite FK of kyp_step_input (an input stays inside its revision).
    CONSTRAINT uq_kyp_material_rev_id UNIQUE (revision_id, material_id),
    CONSTRAINT chk_kyp_material_ref_key CHECK (ref_key ~ '^[A-Za-z0-9_-]+$'),
    CONSTRAINT chk_kyp_material_group CHECK (group_no BETWEEN 1 AND 50),
    CONSTRAINT chk_kyp_material_denier CHECK (denier BETWEEN 0 AND 100000),
    CONSTRAINT chk_kyp_material_filament CHECK (filament BETWEEN 0 AND 100000),
    CONSTRAINT chk_kyp_material_sort CHECK (sort_order BETWEEN 0 AND 10000)
);
CREATE INDEX IF NOT EXISTS idx_kyp_material_revision ON kyp_material (revision_id, sort_order);

CREATE TABLE IF NOT EXISTS kyp_step (
    step_id           BIGSERIAL     PRIMARY KEY,
    revision_id       BIGINT        NOT NULL REFERENCES kyp_revision (revision_id) ON DELETE CASCADE,
    -- A, B, B1, ... unique per revision; other steps refer to it.
    label             VARCHAR(10)   NOT NULL,
    process_type_code VARCHAR(30)   NOT NULL REFERENCES kyp_process_type (code),
    sort_order        INT           NOT NULL DEFAULT 0,
    output_text       VARCHAR(500)  NOT NULL DEFAULT '',
    tpm               NUMERIC(10, 4),
    twist_direction   VARCHAR(1),
    notes             VARCHAR(1000) NOT NULL DEFAULT '',
    position_x        DOUBLE PRECISION,
    position_y        DOUBLE PRECISION,
    CONSTRAINT uq_kyp_step_label UNIQUE (revision_id, label),
    CONSTRAINT uq_kyp_step_rev_id UNIQUE (revision_id, step_id),
    CONSTRAINT chk_kyp_step_label CHECK (label ~ '^[A-Z][A-Z0-9]*$'),
    CONSTRAINT chk_kyp_step_tpm CHECK (tpm IS NULL OR tpm >= 0),
    CONSTRAINT chk_kyp_step_twist CHECK (twist_direction IS NULL OR twist_direction IN ('S', 'Z')),
    CONSTRAINT chk_kyp_step_sort CHECK (sort_order BETWEEN 0 AND 10000)
);
CREATE INDEX IF NOT EXISTS idx_kyp_step_revision ON kyp_step (revision_id, sort_order);
CREATE INDEX IF NOT EXISTS idx_kyp_step_process_type ON kyp_step (process_type_code);

-- One input of a step: a material OR the output of another step of the same revision.
-- revision_id is repeated here so composite FKs keep both ends inside one revision.
CREATE TABLE IF NOT EXISTS kyp_step_input (
    input_id           BIGSERIAL PRIMARY KEY,
    revision_id        BIGINT    NOT NULL,
    step_id            BIGINT    NOT NULL,
    source_material_id BIGINT,
    source_step_id     BIGINT,
    position           VARCHAR(6),
    -- Ends per creel (the "X3" of the flow chart, PRD K4).
    ends               INT       NOT NULL DEFAULT 1,
    sort_order         INT       NOT NULL DEFAULT 0,
    CONSTRAINT fk_kyp_step_input_step FOREIGN KEY (revision_id, step_id)
        REFERENCES kyp_step (revision_id, step_id) ON DELETE CASCADE,
    CONSTRAINT fk_kyp_step_input_material FOREIGN KEY (revision_id, source_material_id)
        REFERENCES kyp_material (revision_id, material_id) ON DELETE CASCADE,
    CONSTRAINT fk_kyp_step_input_source_step FOREIGN KEY (revision_id, source_step_id)
        REFERENCES kyp_step (revision_id, step_id) ON DELETE CASCADE,
    -- Exactly one source per input (like chk_crm_one_ref). Cycles are checked in the domain.
    CONSTRAINT chk_kyp_step_input_one_ref CHECK ((source_material_id IS NULL) <> (source_step_id IS NULL)),
    CONSTRAINT chk_kyp_step_input_not_self CHECK (source_step_id IS NULL OR source_step_id <> step_id),
    CONSTRAINT chk_kyp_step_input_position CHECK (position IS NULL OR position IN ('TOP', 'BOTTOM')),
    CONSTRAINT chk_kyp_step_input_ends CHECK (ends BETWEEN 1 AND 999),
    CONSTRAINT chk_kyp_step_input_sort CHECK (sort_order BETWEEN 0 AND 1000)
);
CREATE INDEX IF NOT EXISTS idx_kyp_step_input_step ON kyp_step_input (step_id, sort_order);
CREATE INDEX IF NOT EXISTS idx_kyp_step_input_material ON kyp_step_input (source_material_id) WHERE source_material_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_kyp_step_input_source_step ON kyp_step_input (source_step_id) WHERE source_step_id IS NOT NULL;
-- The same source at the same position twice is meaningless (ends carries the count).
CREATE UNIQUE INDEX IF NOT EXISTS uq_kyp_step_input_material ON kyp_step_input (step_id, source_material_id, COALESCE(position, ''))
    WHERE source_material_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_kyp_step_input_step ON kyp_step_input (step_id, source_step_id, COALESCE(position, ''))
    WHERE source_step_id IS NOT NULL;

-- Machines used by a step (mst_machine, optional).
CREATE TABLE IF NOT EXISTS kyp_step_machine (
    step_id    BIGINT NOT NULL REFERENCES kyp_step (step_id) ON DELETE CASCADE,
    machine_id UUID   NOT NULL REFERENCES mst_machine (mc_id),
    PRIMARY KEY (step_id, machine_id)
);
CREATE INDEX IF NOT EXISTS idx_kyp_step_machine_machine ON kyp_step_machine (machine_id);

-- Parameter rows of a step (rows, not JSON, so they print in order and are searchable; KD-02).
CREATE TABLE IF NOT EXISTS kyp_step_param (
    param_id   BIGSERIAL    PRIMARY KEY,
    step_id    BIGINT       NOT NULL REFERENCES kyp_step (step_id) ON DELETE CASCADE,
    label      VARCHAR(100) NOT NULL,
    value      VARCHAR(200) NOT NULL DEFAULT '',
    unit       VARCHAR(30)  NOT NULL DEFAULT '',
    sort_order INT          NOT NULL DEFAULT 0,
    CONSTRAINT chk_kyp_step_param_sort CHECK (sort_order BETWEEN 0 AND 1000)
);
CREATE INDEX IF NOT EXISTS idx_kyp_step_param_step ON kyp_step_param (step_id, sort_order);

-- =============================================================================
-- SEED MASTER DATA (PRD F1.1-F1.3; extendable through KypMasterService)
-- =============================================================================

INSERT INTO kyp_process_type (code, name, sort_order, created_by) VALUES
    ('PLY',               'Ply',                10, 'seed'),
    ('TFO',               'TFO',                20, 'seed'),
    ('CABLING',           'Cabling',            30, 'seed'),
    ('AUTOCLAVE',         'Autoclave',          40, 'seed'),
    ('SUPERBA_HEATSET',   'Superba Heatset',    50, 'seed'),
    ('SUPERBA_DYEING',    'Superba Dyeing',     60, 'seed'),
    ('MEERABAH_HEATSET',  'Meerabah Heatset',   70, 'seed'),
    ('HANK_WINDER',       'Hank Winder',        80, 'seed'),
    ('PRE_HEATSET',       'Pre-Heatset',        90, 'seed'),
    ('SPACE_DYEING',      'Space Dyeing',      100, 'seed'),
    ('COLOR_FIXING',      'Color Fixing',      110, 'seed'),
    ('WASHING_SOFTENING', 'Washing + Softening', 120, 'seed'),
    ('HIDRO_EXTRACT',     'Hidro Extract',     130, 'seed'),
    ('DRYING',            'Drying',            140, 'seed'),
    ('HANK_TO_CONE',      'Hank to Cone',      150, 'seed')
ON CONFLICT (code) DO NOTHING;

INSERT INTO kyp_classification (code, name, sort_order, created_by) VALUES
    ('DOPEDYED',         'Dopedyed',           10, 'seed'),
    ('SPACE_DYED',       'Space Dyed',         20, 'seed'),
    ('MELANGE_DOPEDYED', 'Melange Dopedyed',   30, 'seed'),
    ('HANK_SPACEDYED',   'Hank Spacedyed',     40, 'seed')
ON CONFLICT (code) DO NOTHING;

INSERT INTO kyp_material_type (code, name, sort_order, relevant_fields, created_by) VALUES
    ('BASE_POY',    'BASE POY',    10, ARRAY['SUITABLE_LINE', 'DENIER', 'FILAMENT', 'LUSTER', 'CROSS_SECTION', 'TRIAL_CODE', 'ITEM_CODE'], 'seed'),
    ('DTY',         'DTY',         20, ARRAY['DENIER', 'FILAMENT', 'LUSTER', 'SHADE_NAME', 'CROSS_SECTION', 'TRIAL_CODE', 'ITEM_CODE'], 'seed'),
    ('ATY',         'ATY',         30, ARRAY['DENIER', 'FILAMENT', 'LUSTER', 'SHADE_NAME', 'CROSS_SECTION', 'TRIAL_CODE', 'ITEM_CODE'], 'seed'),
    ('CATIONIC_DTY','CATIONIC DTY',40, ARRAY['DENIER', 'FILAMENT', 'LUSTER', 'SHADE_NAME', 'CROSS_SECTION', 'TRIAL_CODE', 'ITEM_CODE'], 'seed')
ON CONFLICT (code) DO NOTHING;
