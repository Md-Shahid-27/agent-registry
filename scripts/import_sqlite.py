"""One-time offline import into an empty, already migrated PostgreSQL registry."""

import os
import sqlite3
import subprocess
import sys
import tempfile
from pathlib import Path


def text(value):
    # Encode all identifiers as hex as well as the protobuf bytes.
    return f"convert_from(decode('{value.encode().hex()}','hex'),'UTF8')"


def main():
    source = Path(sys.argv[1]).resolve(strict=True)
    url = os.environ["DATABASE_URL"]
    if not url:
        raise SystemExit("DATABASE_URL is required")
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
            print(f"INSERT INTO agent_heads VALUES ({text(agent)},{int(latest)});", file=sql)
        for agent, version, published, config in db.execute(
            "SELECT agent_id,version,published,config FROM revisions"
        ):
            print(
                f"INSERT INTO revisions VALUES ({text(agent)},{int(version)},"
                f"{bool(published)},decode('{config.hex()}','hex'));",
                file=sql,
            )
        for system, agent, version in db.execute("SELECT system,agent_id,version FROM selections"):
            print(
                f"INSERT INTO selections VALUES ({text(system)},{text(agent)},{int(version)});",
                file=sql,
            )
        db.close()
        sql.seek(0)
        subprocess.run(
            ["psql", "-d", url, "-X", "--single-transaction", "-v", "ON_ERROR_STOP=1", "-f", "-"],
            stdin=sql,
            check=True,
        )


if __name__ == "__main__":
    main()
