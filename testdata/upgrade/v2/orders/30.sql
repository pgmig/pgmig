CREATE OR REPLACE FUNCTION calc(x bigint) RETURNS bigint LANGUAGE sql RETURN x+2;
CREATE OR REPLACE FUNCTION total() RETURNS bigint LANGUAGE sql RETURN 2::bigint;
CREATE OR REPLACE VIEW info AS SELECT orders.total() AS total, orders.retained() AS n;
