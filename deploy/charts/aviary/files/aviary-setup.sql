-- Creates the user of Aviary's Supervisors and its schema, in the database
-- that Agent Substrate uses. Run it once, after Substrate's
-- files/substrate-setup.sql and as the same user, with the new user's name and
-- password:
--
--   psql --set=ON_ERROR_STOP=1 --set=aviary_user=aviary \
--       --set=aviary_password=... --file=aviary-setup.sql
--
-- https://aviary-project.dev/operate/storage/#database has the commands for both,
-- and says who can run them.
--
-- The Supervisors keep their tables in the schema named as their user, which
-- PostgreSQL's default search path selects.

CREATE ROLE :"aviary_user" LOGIN PASSWORD :'aviary_password';
CREATE SCHEMA :"aviary_user" AUTHORIZATION :"aviary_user";
