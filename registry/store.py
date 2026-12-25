"""Transactional SQLite storage for immutable configurations and system bindings."""

import re
import sqlite3
from contextlib import closing
from pathlib import Path

import grpc

from registry_api import registry_pb2 as api

SCHEMA = """
CREATE TABLE IF NOT EXISTS revisions (
    agent_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    published INTEGER NOT NULL DEFAULT 0,
    config BLOB NOT NULL,
    PRIMARY KEY (agent_id, version)
);
CREATE TABLE IF NOT EXISTS selections (
    system TEXT PRIMARY KEY,
    agent_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    FOREIGN KEY (agent_id, version) REFERENCES revisions(agent_id, version)
);
"""


class RegistryError(Exception):
    def __init__(self, code, message):
        super().__init__(message)
        self.code = code


def require(condition, reason, code=grpc.StatusCode.INVALID_ARGUMENT):
    if not condition:
        raise RegistryError(code, reason)


def identifier(value):
    require(re.fullmatch(r"[a-z][a-z0-9_-]{0,62}", value), "Invalid identifier")
    return value


def validate(config):
    require(config.system_prompt.strip() and len(config.system_prompt) <= 16000, "Invalid prompt")
    require(re.fullmatch(r"[A-Za-z0-9_./:-]{0,128}", config.model), "Invalid model")
    require(config.max_steps <= 100 and config.timeout_seconds <= 3600, "Invalid budget")
    require(
        len(config.access) <= 16 and len({a.server for a in config.access}) == len(config.access),
        "Duplicate or excessive MCP servers",
    )
    require(sum(len(a.tools) for a in config.access) <= 128, "Too many tools")
    for access in config.access:
        require(re.fullmatch(r"[a-z][a-z0-9_]{0,30}", access.server), "Invalid server")
        require(
            access.tools and len(set(access.tools)) == len(access.tools),
            "Expected unique tool names",
        )
        for name in access.tools:
            require(re.fullmatch(r"[A-Za-z0-9_-]{1,64}", name), "Invalid tool name")


def revision(row):
    require(row is not None, "Configuration not found", grpc.StatusCode.NOT_FOUND)
    return api.Revision(
        agent_id=row[0],
        version=row[1],
        status=api.Revision.PUBLISHED if row[2] else api.Revision.DRAFT,
        config=api.Configuration.FromString(row[3]),
    )


def get(db, agent_id, version=0, published=False):
    identifier(agent_id)
    row = db.execute(
        """SELECT * FROM revisions WHERE agent_id=? AND (?=0 OR version=?)
                  AND (?=0 OR published=1) ORDER BY version DESC LIMIT 1""",
        (agent_id, version, version, published),
    ).fetchone()
    return revision(row)


class Store:
    def __init__(self, path: Path):
        self.path = path
        path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        with closing(sqlite3.connect(path)) as db:
            db.executescript(SCHEMA)

    def execute(self, method, request):
        with closing(sqlite3.connect(self.path, timeout=3)) as db, db:
            db.execute("PRAGMA foreign_keys=ON")
            if method in {"CreateAgent", "DraftAgent", "PublishAgent", "SelectConfig"}:
                # Serialize the version check and the write across all workers.
                db.execute("BEGIN IMMEDIATE")
            return getattr(self, method)(db, request)

    def CreateAgent(self, db, req):
        validate(req.config)
        agent = identifier(req.agent_id)
        exists = db.execute("SELECT 1 FROM revisions WHERE agent_id=?", (agent,)).fetchone()
        require(not exists, "Agent already exists", grpc.StatusCode.ALREADY_EXISTS)
        db.execute(
            "INSERT INTO revisions VALUES (?,1,0,?)", (agent, req.config.SerializeToString())
        )
        return get(db, agent)

    def DraftAgent(self, db, req):
        validate(req.config)
        latest = get(db, req.agent_id)
        require(latest.version == req.expected_version, "Stale draft", grpc.StatusCode.ABORTED)
        db.execute(
            "INSERT INTO revisions VALUES (?,?,0,?)",
            (req.agent_id, latest.version + 1, req.config.SerializeToString()),
        )
        return get(db, req.agent_id)

    def PublishAgent(self, db, req):
        latest = get(db, req.agent_id)
        require(
            latest.version == req.version,
            "Publish the latest version only",
            grpc.StatusCode.ABORTED,
        )
        db.execute(
            "UPDATE revisions SET published=1 WHERE agent_id=? AND version=?",
            (req.agent_id, req.version),
        )
        return get(db, req.agent_id)

    def GetAgent(self, db, req):
        return get(db, req.agent_id, req.version)

    def ListAgents(self, db, req):
        require(req.limit <= 100, "Page limit exceeds 100")
        rows = db.execute(
            """SELECT r.* FROM revisions r JOIN
          (SELECT agent_id,max(version) AS version FROM revisions WHERE agent_id>?
           GROUP BY agent_id ORDER BY agent_id LIMIT ?) latest USING(agent_id,version)
           ORDER BY r.agent_id""",
            (req.after_id, req.limit or 50),
        )
        return api.AgentList(agents=[revision(r) for r in rows])

    def SelectConfig(self, db, req):
        identifier(req.system)
        require(req.version > 0, "Selection needs an explicit version")
        selected = get(db, req.agent_id, req.version, published=True)
        db.execute(
            """INSERT INTO selections VALUES (?,?,?) ON CONFLICT(system) DO UPDATE
            SET agent_id=excluded.agent_id,version=excluded.version""",
            (req.system, req.agent_id, req.version),
        )
        return selected

    def ResolveAgent(self, db, req):
        if req.WhichOneof("selector") == "system":
            selection = db.execute(
                "SELECT agent_id,version FROM selections WHERE system=?", (identifier(req.system),)
            ).fetchone()
            require(selection, "Unknown system", grpc.StatusCode.NOT_FOUND)
            return get(db, *selection, published=True)
        return get(db, req.agent_id, published=True)
