"""One-time offline import into an empty, already migrated PostgreSQL registry."""

import os
import sqlite3
import subprocess
import sys
import tempfile
from pathlib import Path
from urllib.parse import parse_qs, unquote, urlparse


def text(value):
    # Encode all identifiers as hex as well as the protobuf bytes.
    return f"convert_from(decode('{value.encode().hex()}','hex'),'UTF8')"


def build_psql_env(url):
    parsed = urlparse(url)
    if parsed.scheme not in {"postgres", "postgresql"}:
        raise SystemExit("DATABASE_URL must be a postgres:// or postgresql:// URI")
    env = os.environ.copy()
    for stale in (
        "PGHOST",
        "PGPORT",
        "PGUSER",
        "PGPASSWORD",
        "PGDATABASE",
        "PGSSLMODE",
        "PGSSLROOTCERT",
        "PGSSLCERT",
        "PGSSLKEY",
        "PGOPTIONS",
    ):
        env.pop(stale, None)
    if parsed.hostname:
        env["PGHOST"] = parsed.hostname
    if parsed.port:
        env["PGPORT"] = str(parsed.port)
    if parsed.username:
        env["PGUSER"] = unquote(parsed.username)
    if parsed.password is not None:
        env["PGPASSWORD"] = unquote(parsed.password)
    db_name = parsed.path.lstrip("/")
    if db_name:
        env["PGDATABASE"] = unquote(db_name)
    query = parse_qs(parsed.query)
    for param, env_key in (
        ("sslmode", "PGSSLMODE"),
        ("sslrootcert", "PGSSLROOTCERT"),
        ("sslcert", "PGSSLCERT"),
        ("sslkey", "PGSSLKEY"),
        ("options", "PGOPTIONS"),
        ("host", "PGHOST"),
    ):
        if param in query and query[param]:
            env[env_key] = query[param][0]
    return env


def main():
    if len(sys.argv) != 2:
        raise SystemExit("Usage: python3 scripts/import_sqlite.py <path-to-agents.db>")
    source = Path(sys.argv[1]).resolve(strict=True)
    url = os.environ.get("DATABASE_URL", "").strip()
    if not url:
        raise SystemExit("DATABASE_URL is required")
    env = build_psql_env(url)

    db = sqlite3.connect(source.as_uri() + "?mode=ro", uri=True)
    db.execute("BEGIN")
    with tempfile.TemporaryFile(mode="w+") as sql:
        print(
            """LOCK TABLE agent_heads, revisions, selections IN ACCESS EXCLUSIVE MODE;
        DO $$ BEGIN IF EXISTS (SELECT 1 FROM agent_heads) THEN
            RAISE EXCEPTION 'Target registry must be empty';
        END IF; END $$;""",
            file=sql,
        )
        for agent, latest in db.execute(
            "SELECT agent_id,max(version) FROM revisions GROUP BY agent_id"
        ):
            print(
                f"INSERT INTO agent_heads(agent_id, latest_version) VALUES ({text(agent)},{int(latest)});",
                file=sql,
            )
        for agent, version, published, config in db.execute(
            "SELECT agent_id,version,published,config FROM revisions"
        ):
            print(
                f"INSERT INTO revisions(agent_id, version, published, config) VALUES ({text(agent)},{int(version)},"
                f"{bool(published)},decode('{config.hex()}','hex'));",
                file=sql,
            )
        for system, agent, version in db.execute("SELECT system,agent_id,version FROM selections"):
            print(
                f"INSERT INTO selections(system, agent_id, version) VALUES ({text(system)},{text(agent)},{int(version)});",
                file=sql,
            )
        db.close()
        sql.seek(0)
        # Credentials are passed via PG* environment variables, never in argv.
        subprocess.run(
            ["psql", "-X", "--single-transaction", "-v", "ON_ERROR_STOP=1", "-f", "-"],
            stdin=sql,
            env=env,
            check=True,
        )


if __name__ == "__main__":
    main()
