-- KD-11: a material may be made from other materials of the same revision (POY -> ATY/DTY).
-- Only materials, never steps; the cycle check of the material graph is done in the domain on save.
CREATE TABLE IF NOT EXISTS kyp_material_source (
    material_source_id BIGSERIAL PRIMARY KEY,
    revision_id        BIGINT    NOT NULL,
    material_id        BIGINT    NOT NULL,
    source_material_id BIGINT    NOT NULL,
    -- Ends taken from the source (the "X3" of the flow chart).
    ends               INT       NOT NULL DEFAULT 1,
    sort_order         INT       NOT NULL DEFAULT 0,
    -- Composite FKs keep both ends inside the same revision.
    CONSTRAINT fk_kyp_material_source_material FOREIGN KEY (revision_id, material_id)
        REFERENCES kyp_material (revision_id, material_id) ON DELETE CASCADE,
    CONSTRAINT fk_kyp_material_source_source FOREIGN KEY (revision_id, source_material_id)
        REFERENCES kyp_material (revision_id, material_id) ON DELETE CASCADE,
    CONSTRAINT uq_kyp_material_source UNIQUE (material_id, source_material_id),
    CONSTRAINT chk_kyp_material_source_not_self CHECK (source_material_id <> material_id),
    CONSTRAINT chk_kyp_material_source_ends CHECK (ends BETWEEN 1 AND 999),
    CONSTRAINT chk_kyp_material_source_sort CHECK (sort_order BETWEEN 0 AND 1000)
);
CREATE INDEX IF NOT EXISTS idx_kyp_material_source_revision ON kyp_material_source (revision_id, material_id, sort_order);
CREATE INDEX IF NOT EXISTS idx_kyp_material_source_source ON kyp_material_source (source_material_id);
