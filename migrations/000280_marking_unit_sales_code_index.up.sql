CREATE INDEX CONCURRENTLY IF NOT EXISTS marking_unit_sales_code_idx
ON marking_unit_sales (left(marking, 31));
