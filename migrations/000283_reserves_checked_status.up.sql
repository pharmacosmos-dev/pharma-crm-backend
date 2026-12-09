-- "checked" — menejer hujjatni tekshirib bo'ldi: kassir/zaveduyushiy endi unga qo'sha olmaydi
-- (quick-add yangi 'new' hujjat ochadi), 1C esa faqat shu holatdagi hujjatni olib 'done' qiladi.
ALTER TABLE reserves DROP CONSTRAINT IF EXISTS reserves_status_check;
ALTER TABLE reserves
    ADD CONSTRAINT reserves_status_check CHECK ("status" IN ('new', 'checking', 'checked', 'done'));
