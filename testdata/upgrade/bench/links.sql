CREATE TEMP VIEW plan AS
WITH linked AS (
  SELECT DISTINCT d.classid, d.objid
  FROM pg_depend d JOIN pg_proc p ON d.refclassid='pg_proc'::regclass AND d.refobjid=p.oid
  WHERE p.pronamespace=to_regnamespace('orders') AND d.deptype='n'
), actions(kind, tbl, object_id, remove_sql, create_sql, extra_sql, comment_on, description) AS (
  SELECT CASE c.contype WHEN 'f' THEN 'FK' ELSE 'CHECK' END, c.conrelid, c.oid,
         format('ALTER TABLE %s DROP CONSTRAINT %I RESTRICT',c.conrelid::regclass,c.conname),
         format('ALTER TABLE %s ADD CONSTRAINT %I %s',c.conrelid::regclass,c.conname,pg_get_constraintdef(c.oid)),
         NULL::text,format('CONSTRAINT %I ON %s',c.conname,c.conrelid::regclass),obj_description(c.oid,'pg_constraint')
  FROM pg_constraint c
  WHERE (c.contype='f' AND EXISTS (SELECT FROM pg_class t WHERE t.oid=c.confrelid AND t.relnamespace=to_regnamespace('orders')))
     OR (c.contype='c' AND ('pg_constraint'::regclass,c.oid) IN (SELECT * FROM linked))
  UNION ALL
  SELECT 'DEFAULT', adrelid, a.oid,
         format('ALTER TABLE %s ALTER COLUMN %I DROP DEFAULT',adrelid::regclass,attname),
         format('ALTER TABLE %s ALTER COLUMN %I SET DEFAULT %s',adrelid::regclass,attname,pg_get_expr(adbin,adrelid)),
         NULL,NULL,NULL
  FROM pg_attrdef a JOIN pg_attribute ON attrelid=adrelid AND attnum=adnum
  WHERE attgenerated='' AND ('pg_attrdef'::regclass,a.oid) IN (SELECT * FROM linked)
  UNION ALL
  SELECT 'TRIGGER', tgrelid, t.oid,
         format('DROP TRIGGER %I ON %s RESTRICT',tgname,tgrelid::regclass),
         pg_get_triggerdef(t.oid),
         format('ALTER TABLE %s %s TRIGGER %I',tgrelid::regclass,
           CASE tgenabled WHEN 'A' THEN 'ENABLE ALWAYS' WHEN 'R' THEN 'ENABLE REPLICA'
                          WHEN 'D' THEN 'DISABLE' ELSE 'ENABLE' END,tgname),
         format('TRIGGER %I ON %s',tgname,tgrelid::regclass),obj_description(t.oid,'pg_trigger')
  FROM pg_trigger t WHERE NOT tgisinternal AND ('pg_trigger'::regclass,t.oid) IN (SELECT * FROM linked)
  UNION ALL
  SELECT 'INDEX',indrelid,indexrelid,
         format('DROP INDEX %s RESTRICT',indexrelid::regclass),pg_get_indexdef(indexrelid),
         NULL,format('INDEX %s',indexrelid::regclass),obj_description(indexrelid,'pg_class')
  FROM pg_index i WHERE ('pg_class'::regclass,indexrelid) IN (SELECT * FROM linked)
    AND indisvalid AND NOT indisprimary AND NOT indisexclusion
)
SELECT kind, tbl, object_id, remove_sql, create_sql, extra_sql,
       CASE WHEN description IS NOT NULL THEN format('COMMENT ON %s IS %L',comment_on,description) END AS comment_sql
FROM actions JOIN pg_class t ON t.oid=tbl
WHERE t.relnamespace='pers'::regnamespace AND t.relkind='r';
