"""Transactional SQLite storage for immutable configurations and system bindings."""

import os
import sqlite3
from contextlib import closing
from pathlib import Path

import grpc

from registry_api import registry_pb2 as api

from .configuration import RegistryError, identifier, models, normalize, require, validate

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
            db.execute("PRAGMA journal_mode=WAL")
            db.executescript(SCHEMA)
        os.chmod(path, 0o600)

    def execute(self, method, request):
        with closing(sqlite3.connect(self.path, timeout=3)) as db, db:
            db.execute("PRAGMA foreign_keys=ON")
            if method in {
                "CreateAgent",
                "DraftAgent",
                "PublishAgent",
                "SelectConfig",
                "UpdateAgent",
                "RestoreVersion",
            }:
                # Serialize the version check and the write across all workers.
                db.execute("BEGIN IMMEDIATE")
            return getattr(self, method)(db, request)

    def CreateAgent(self, db, req):
        config = normalize(req.config)
        agent = identifier(req.agent_id)
        exists = db.execute("SELECT 1 FROM revisions WHERE agent_id=?", (agent,)).fetchone()
        require(not exists, "Agent already exists", grpc.StatusCode.ALREADY_EXISTS)
        db.execute("INSERT INTO revisions VALUES (?,1,0,?)", (agent, config.SerializeToString()))
        return get(db, agent)

    def DraftAgent(self, db, req):
        config = normalize(req.config)
        latest = get(db, req.agent_id)
        require(latest.version == req.expected_version, "Stale draft", grpc.StatusCode.ABORTED)
        db.execute(
            "INSERT INTO revisions VALUES (?,?,0,?)",
            (req.agent_id, latest.version + 1, config.SerializeToString()),
        )
        return get(db, req.agent_id)

    def ListModels(self, db, req):
        return api.ModelList(models=models())

    def ListVersions(self, db, req):
        require(req.limit <= 100, "Page limit exceeds 100")
        rows = db.execute(
            """SELECT * FROM revisions WHERE agent_id=? AND (?=0 OR version<?)
            ORDER BY version DESC LIMIT ?""",
            (identifier(req.agent_id), req.before_version, req.before_version, req.limit or 50),
        )
        return api.AgentList(agents=[revision(row) for row in rows])

    def UpdateAgent(self, db, req):
        """Apply only named fields, preserving explicit zeros and untouched tool grants."""
        latest = get(db, req.agent_id)
        require(req.expected_version == latest.version, "Stale update", grpc.StatusCode.ABORTED)
        fields = set(req.fields) or {field.name for field, _ in req.config.ListFields()}
        known = api.Configuration.DESCRIPTOR.fields_by_name
        require(fields and fields.issubset(known), "Specify valid configuration fields")
        require(all(field.name in fields for field, _ in req.config.ListFields()), "Unmasked field")
        config = latest.config
        for key in fields:
            config.ClearField(key)
            if key == "access":
                config.access.extend(req.config.access)
            elif not known[key].has_presence or req.config.HasField(key):
                setattr(config, key, getattr(req.config, key))
        return self.DraftAgent(
            db,
            api.DraftRequest(
                agent_id=req.agent_id, expected_version=req.expected_version, config=config
            ),
        )

    def RestoreVersion(self, db, req):
        require(req.source_version > 0, "Choose a source version")
        source = get(db, req.agent_id, req.source_version)
        return self.DraftAgent(
            db,
            api.DraftRequest(
                agent_id=req.agent_id, expected_version=req.expected_version, config=source.config
            ),
        )

    def PublishAgent(self, db, req):
        latest = get(db, req.agent_id)
        require(
            latest.version == req.version,
            "Publish the latest version only",
            grpc.StatusCode.ABORTED,
        )
        validate(latest.config)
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
        validate(selected.config)
        db.execute(
            """INSERT INTO selections VALUES (?,?,?) ON CONFLICT(system) DO UPDATE
            SET agent_id=excluded.agent_id,version=excluded.version""",
            (req.system, req.agent_id, req.version),
        )
        return selected

    def ResolveAgent(self, db, req):
        if req.WhichOneof("selector") == "system":
            require(not req.version, "System selection is already pinned")
            selection = db.execute(
                "SELECT agent_id,version FROM selections WHERE system=?", (identifier(req.system),)
            ).fetchone()
            require(selection, "Unknown system", grpc.StatusCode.NOT_FOUND)
            selected = get(db, *selection, published=True)
        else:
            selected = get(db, req.agent_id, req.version, published=True)
        try:
            validate(selected.config)
        except RegistryError as error:
            raise RegistryError(
                grpc.StatusCode.FAILED_PRECONDITION,
                "Publish a valid configuration with explicit model and limits",
            ) from error
        return selected
