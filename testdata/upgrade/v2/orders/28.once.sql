DROP VIEW IF EXISTS orders.info RESTRICT;
DROP FUNCTION IF EXISTS orders.calc(integer), orders.obsolete(), orders.total() RESTRICT;
ALTER TABLE pers.orders ADD COLUMN amount integer;
UPDATE pers.orders SET amount=qty*2;
