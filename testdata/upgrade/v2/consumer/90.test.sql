SELECT pgmig.assert_count(2);
SELECT pgmig.assert_eq('consumer', consumer.result(), 2::bigint);
SELECT pgmig.assert_eq('overload', orders.calc('ok'::text), 'ok');
