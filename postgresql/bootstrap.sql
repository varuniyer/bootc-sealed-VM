\set postgresql_experiments_password_hash `cat`
-- experiments creates each project's roles, and PostgreSQL gives it power over the roles it creates alone.
CREATE ROLE experiments LOGIN CREATEROLE PASSWORD :'postgresql_experiments_password_hash';
CREATE DATABASE experiments OWNER experiments;
REVOKE CONNECT, TEMPORARY ON DATABASE postgres, template1, experiments FROM PUBLIC;
-- wireguard-peers logs in as this role through pg_ident.conf's map, and reads the job peers.
CREATE ROLE wireguard_sync LOGIN;
GRANT CONNECT ON DATABASE experiments TO wireguard_sync;
-- postgresql.conf reserves connections for these two roles, so job roles whose sessions fill the rest
-- leave the operator and wireguard-peers one each.
GRANT pg_use_reserved_connections TO experiments, wireguard_sync;

\connect experiments
-- postgres owns the schema and its function, which no role that a peer logs in as can change, and
-- wireguard-peers computes each job's address from the block and job number the function returns.
CREATE SCHEMA wireguard;
GRANT USAGE ON SCHEMA wireguard TO experiments, wireguard_sync;
-- wireguard.project maps each project schema whose jobs join the tunnel to the block 10.<block>.0.0/16 of its jobs' addresses.
CREATE TABLE wireguard.project (
    schema_name name PRIMARY KEY,
    block smallint NOT NULL UNIQUE CHECK (block BETWEEN 1 AND 255)
);
GRANT SELECT, INSERT, UPDATE, DELETE ON wireguard.project TO experiments;
GRANT SELECT ON wireguard.project TO wireguard_sync;
-- job_peers returns each job of a listed schema's wireguard_peers view with the schema's block, at most 65535
-- jobs of one view. It skips and logs a job number outside 1 to 65535 and a view it cannot read.
CREATE FUNCTION wireguard.job_peers() RETURNS TABLE (block smallint, job_number integer, public_key text, preshared_key text)
LANGUAGE plpgsql STABLE SET search_path = pg_catalog AS $$
DECLARE
    listed record;
    admitted record;
BEGIN
    FOR listed IN SELECT project.schema_name, project.block FROM wireguard.project ORDER BY project.block LOOP
        BEGIN
            FOR admitted IN EXECUTE pg_catalog.format('SELECT job_number, public_key, preshared_key FROM %I.wireguard_peers LIMIT 65535', listed.schema_name) LOOP
                IF admitted.job_number BETWEEN 1 AND 65535 THEN
                    block := listed.block;
                    job_number := admitted.job_number;
                    public_key := admitted.public_key;
                    preshared_key := admitted.preshared_key;
                    RETURN NEXT;
                ELSE
                    RAISE WARNING 'Job % of schema % lies outside 1 to 65535, so it gets no tunnel address.', admitted.job_number, listed.schema_name;
                END IF;
            END LOOP;
        EXCEPTION WHEN OTHERS THEN
            RAISE WARNING 'job_peers skipped the jobs of schema %: %', listed.schema_name, SQLERRM;
        END;
    END LOOP;
END
$$;
REVOKE EXECUTE ON FUNCTION wireguard.job_peers() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION wireguard.job_peers() TO wireguard_sync;
