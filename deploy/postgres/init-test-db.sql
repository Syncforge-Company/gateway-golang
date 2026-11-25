-- Runs once, on the first start of the Postgres container: the database the integration tests wipe.
CREATE DATABASE gateway_test OWNER gateway;
