"""Serve the registry on a private local socket."""

import os
import sqlite3
import stat
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import grpc

from registry_api import registry_pb2_grpc

from .store import RegistryError, Store


class Service(registry_pb2_grpc.AgentRegistryServicer):
    def __init__(self, store):
        self.store = store

    def dispatch(self, method, request, context):
        try:
            return self.store.execute(method, request)
        except RegistryError as error:
            context.abort(error.code, str(error))
        except sqlite3.Error:
            context.abort(grpc.StatusCode.UNAVAILABLE, "Registry storage unavailable")
        except Exception:
            context.abort(grpc.StatusCode.INTERNAL, "Internal registry error")

    def CreateAgent(self, request, context):
        return self.dispatch("CreateAgent", request, context)

    def DraftAgent(self, request, context):
        return self.dispatch("DraftAgent", request, context)

    def UpdateAgent(self, request, context):
        return self.dispatch("UpdateAgent", request, context)

    def ListVersions(self, request, context):
        return self.dispatch("ListVersions", request, context)

    def RestoreVersion(self, request, context):
        return self.dispatch("RestoreVersion", request, context)

    def ListModels(self, request, context):
        return self.dispatch("ListModels", request, context)

    def PublishAgent(self, request, context):
        return self.dispatch("PublishAgent", request, context)

    def GetAgent(self, request, context):
        return self.dispatch("GetAgent", request, context)

    def ListAgents(self, request, context):
        return self.dispatch("ListAgents", request, context)

    def SelectConfig(self, request, context):
        return self.dispatch("SelectConfig", request, context)

    def ResolveAgent(self, request, context):
        return self.dispatch("ResolveAgent", request, context)


def start(path, database):
    old_umask = os.umask(0o077)
    try:
        raw_path = Path(os.path.abspath(str(path)))
        if raw_path.is_symlink():
            raise PermissionError("Socket path must not be a symlink")
        path = raw_path.resolve()
        path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        parent_info = os.lstat(path.parent)
        if not stat.S_ISDIR(parent_info.st_mode) or stat.S_ISLNK(parent_info.st_mode):
            raise PermissionError("Socket parent must be a real directory")
        if parent_info.st_uid != os.getuid():
            raise PermissionError("Socket parent must be owned by current user")
        if parent_info.st_mode & 0o077:
            raise PermissionError("Use a private socket directory (0700)")
        if path.exists() or path.is_symlink():
            sock_info = os.lstat(path)
            if not stat.S_ISSOCK(sock_info.st_mode):
                raise PermissionError("Socket path exists and is not a unix socket")
        server = grpc.server(
            ThreadPoolExecutor(max_workers=8),
            maximum_concurrent_rpcs=64,
            options=[("grpc.max_receive_message_length", 131072)],
        )
        registry_pb2_grpc.add_AgentRegistryServicer_to_server(Service(Store(Path(database))), server)
        server.add_insecure_port("unix:" + str(path))
        server.start()
        if path.exists():
            os.chmod(path, 0o600)
        return server
    finally:
        os.umask(old_umask)


def main():
    os.umask(0o077)
    socket = os.getenv("AGENT_REGISTRY_SOCKET", "run/agent-registry.sock")
    database = os.getenv("AGENT_REGISTRY_DB", "run/agents.db")
    server = start(socket, database)
    try:
        server.wait_for_termination()
    except KeyboardInterrupt:
        server.stop(2).wait()


if __name__ == "__main__":
    main()
