SELECT pgmig.pkg_require('orders',1.0);
CREATE OR REPLACE FUNCTION result() RETURNS bigint LANGUAGE plpgsql AS $$
BEGIN RETURN (SELECT total FROM orders.info); END $$;
