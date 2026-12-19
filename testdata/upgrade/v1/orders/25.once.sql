ALTER TABLE pers.orders ADD CONSTRAINT status_fk FOREIGN KEY(status) REFERENCES orders.states(id) DEFERRABLE,
  ALTER COLUMN status SET DEFAULT orders.start_code(),
  ADD CONSTRAINT quantity CHECK (orders.positive(qty));
CREATE TRIGGER stamp BEFORE INSERT ON pers.orders FOR EACH ROW EXECUTE FUNCTION orders.stamp();
ALTER TABLE pers.orders ENABLE ALWAYS TRIGGER stamp;
CREATE UNIQUE INDEX labels ON pers.orders(orders.norm(label)) INCLUDE(qty) WHERE qty>0;
COMMENT ON INDEX pers.labels IS 'normalized labels';
