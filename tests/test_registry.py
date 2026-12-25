import os
import subprocess
import tempfile
import unittest
import uuid
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from urllib.parse import urlsplit

import grpc

from registry_api import registry_pb2 as api
from registry_api import registry_pb2_grpc as rpc


@unittest.skipUnless(
    os.environ.get("TEST_DATABASE_URL"), "Set TEST_DATABASE_URL for PostgreSQL tests"
)
class RegistryTests(unittest.TestCase):
    def setUp(self):
        folder = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.socket = folder / "registry.sock"
        url = os.environ["TEST_DATABASE_URL"]
        self.schema = "test_" + uuid.uuid4().hex
        self.url = url + ("&" if urlsplit(url).query else "?") + "search_path=" + self.schema

        def sql(statement):
            subprocess.run(
                ["psql", "-d", url, "-qX", "-v", "ON_ERROR_STOP=1"],
                input=statement,
                text=True,
                check=True,
            )

        sql(f"CREATE SCHEMA {self.schema};")
        self.addCleanup(sql, f"DROP SCHEMA {self.schema} CASCADE;")
        for script in sorted(Path("migrations").glob("*.sql")):
            sql(f"SET search_path = {self.schema};" + script.read_text())
        self.launch()

    def launch(self):
        self.server = subprocess.Popen(
            ["bin/server"],
            env=dict(
                os.environ,
                DATABASE_URL=self.url,
                AGENT_REGISTRY_SOCKET=str(self.socket),
                AGENT_MODELS="example,other",
            ),
        )
        self.addCleanup(self.stop_server, self.server)
        channel = self.enterContext(grpc.insecure_channel("unix:" + str(self.socket)))
        grpc.channel_ready_future(channel).result(timeout=5)
        self.stub = rpc.AgentRegistryStub(channel)

    def stop_server(self, server):
        if server.poll() is None:
            server.terminate()
            server.wait(timeout=5)

    def create(self):
        return self.stub.CreateAgent(
            api.CreateRequest(
                agent_id="ops",
                config=api.Configuration(
                    model="example",
                    system_prompt="Check health",
                    access=[api.ToolAccess(server="workspace", tools=["read_get_service_health"])],
                ),
            ),
            timeout=3,
        )

    def assert_code(self, code, method, req):
        with self.assertRaises(grpc.RpcError) as error:
            method(req, timeout=3)
        self.assertEqual(error.exception.code(), code)

    def test_drafts_do_not_replace_selected_revision(self):
        first = self.create()
        self.assertEqual(first.status, api.Revision.DRAFT)
        self.assert_code(
            grpc.StatusCode.NOT_FOUND, self.stub.ResolveAgent, api.ResolveRequest(agent_id="ops")
        )
        selection = api.Selection(system="billing", agent_id="ops", version=1)
        self.assert_code(grpc.StatusCode.NOT_FOUND, self.stub.SelectConfig, selection)
        self.stub.PublishAgent(api.VersionRequest(agent_id="ops", version=1))
        self.stub.SelectConfig(selection)
        draft = self.stub.DraftAgent(
            api.DraftRequest(
                agent_id="ops",
                expected_version=1,
                config=api.Configuration(model="example", system_prompt="New"),
            )
        )
        self.assertEqual(draft.version, 2)
        self.assertEqual(self.stub.GetAgent(api.VersionRequest(agent_id="ops")), draft)
        self.assertEqual(self.stub.ListAgents(api.ListRequest()).agents[0], draft)
        self.assertEqual(self.stub.ResolveAgent(api.ResolveRequest(agent_id="ops")).version, 1)
        self.stub.PublishAgent(api.VersionRequest(agent_id="ops", version=2))
        self.assertEqual(self.stub.ResolveAgent(api.ResolveRequest(agent_id="ops")).version, 2)
        self.stop_server(self.server)
        self.launch()
        active = self.stub.ResolveAgent(api.ResolveRequest(system="billing"))
        self.assertEqual(active.version, 1)
        self.assertEqual(active.config, first.config)

    def test_runtime_policy_roundtrip(self):
        self.create()
        policy = api.Configuration(provider="private", disable_sandbox=True, max_tool_calls=0)
        self.stub.UpdateAgent(api.UpdateRequest(agent_id="ops", expected_version=1, config=policy))
        saved = self.stub.GetAgent(api.VersionRequest(agent_id="ops", version=2)).config
        self.assertTrue(saved.HasField("max_tool_calls"))
        self.assertEqual(saved.max_tool_calls, 0)
        self.assertTrue(saved.disable_sandbox)
        self.assertEqual(saved.provider, "private")
        for invalid in (api.Configuration(provider="https://invalid"), api.Configuration(max_tool_calls=101)):
            self.assert_code(
                grpc.StatusCode.INVALID_ARGUMENT, self.stub.UpdateAgent,
                api.UpdateRequest(agent_id="ops", expected_version=2, config=invalid),
            )
        cleared = self.stub.UpdateAgent(
            api.UpdateRequest(agent_id="ops", expected_version=2,
                              fields=["provider", "disable_sandbox", "max_tool_calls"])
        ).config
        self.assertFalse(cleared.HasField("max_tool_calls"))
        self.assertFalse(cleared.disable_sandbox)
        self.assertEqual(cleared.provider, "")

    def test_duplicate_and_invalid(self):
        self.create()
        self.assert_code(
            grpc.StatusCode.ALREADY_EXISTS,
            self.stub.CreateAgent,
            api.CreateRequest(
                agent_id="ops", config=api.Configuration(model="example", system_prompt="X")
            ),
        )
        self.assert_code(
            grpc.StatusCode.INVALID_ARGUMENT,
            self.stub.CreateAgent,
            api.CreateRequest(
                agent_id="bad",
                config=api.Configuration(
                    model="example",
                    system_prompt="x",
                    access=[api.ToolAccess(server="workspace", tools=["*"])],
                ),
            ),
        )
        self.assert_code(
            grpc.StatusCode.ABORTED,
            self.stub.PublishAgent,
            api.VersionRequest(agent_id="ops", version=4),
        )

    def test_concurrent_edits(self):
        self.create()

        def edit(i):
            try:
                self.stub.DraftAgent(
                    api.DraftRequest(
                        agent_id="ops",
                        expected_version=1,
                        config=api.Configuration(model="example", system_prompt=str(i)),
                    ),
                    timeout=5,
                )
                return grpc.StatusCode.OK
            except grpc.RpcError as error:
                return error.code()

        with ThreadPoolExecutor(max_workers=2) as pool:
            self.assertCountEqual(
                pool.map(edit, [1, 2]), [grpc.StatusCode.OK, grpc.StatusCode.ABORTED]
            )

    def test_partial_update_history_and_restore(self):
        self.create()
        first = self.stub.PublishAgent(api.VersionRequest(agent_id="ops", version=1))
        self.assertEqual(first.config.max_completion_tokens, 2048)
        change = api.UpdateRequest(
            agent_id="ops",
            expected_version=1,
            fields=["temperature", "seed", "top_p", "access"],
            config=api.Configuration(temperature=0, seed=0, top_p=0.8),
        )
        draft = self.stub.UpdateAgent(change)
        self.assertTrue(draft.config.HasField("temperature"))
        self.assertTrue(draft.config.HasField("seed"))
        self.assertEqual(draft.config.model, "example")
        self.assertEqual(draft.config.system_prompt, first.config.system_prompt)
        self.assertEqual(len(draft.config.access), 0)
        self.assert_code(grpc.StatusCode.ABORTED, self.stub.UpdateAgent, change)
        self.assertEqual(self.stub.ResolveAgent(api.ResolveRequest(agent_id="ops")), first)
        restored = self.stub.RestoreVersion(
            api.RestoreRequest(agent_id="ops", expected_version=2, source_version=1)
        )
        self.assertEqual(restored.config, first.config)
        self.assertEqual(restored.status, api.Revision.DRAFT)
        history = self.stub.ListVersions(api.HistoryRequest(agent_id="ops"))
        self.assertEqual([r.version for r in history.agents], [3, 2, 1])

    def test_catalog_and_invalid_settings(self):
        import os
        from unittest.mock import patch

        with patch.dict(os.environ, AGENT_MODELS="example,other"):
            self.assertEqual(
                list(self.stub.ListModels(api.ModelQuery()).models), ["example", "other"]
            )
            for invalid in [
                dict(model=""),
                dict(model="unavailable"),
                dict(top_p=1.1),
                dict(temperature=-1),
                dict(frequency_penalty=float("nan")),
            ]:
                config = api.Configuration(
                    **{"model": "example", "system_prompt": "Test", **invalid}
                )
                self.assert_code(
                    grpc.StatusCode.INVALID_ARGUMENT,
                    self.stub.CreateAgent,
                    api.CreateRequest(agent_id="test", config=config),
                )

    def test_implicit_update_and_explicit_clear(self):
        self.create()
        draft = self.stub.UpdateAgent(
            api.UpdateRequest(
                agent_id="ops",
                expected_version=1,
                config=api.Configuration(temperature=0, seed=0, model="other"),
            )
        )
        self.assertEqual(draft.config.model, "other")
        self.assertTrue(draft.config.HasField("seed"))
        cleared = self.stub.UpdateAgent(
            api.UpdateRequest(agent_id="ops", expected_version=2, fields=["seed", "access"])
        )
        self.assertFalse(cleared.config.HasField("seed"))
        self.assertFalse(cleared.config.access)
        self.assertTrue(cleared.config.HasField("temperature"))
        self.assert_code(
            grpc.StatusCode.NOT_FOUND,
            self.stub.ResolveAgent,
            api.ResolveRequest(agent_id="ops", version=3),
        )
