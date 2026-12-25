"""Call a registry method with protobuf JSON on stdin."""

import argparse
import os
import sys
from pathlib import Path

import grpc
from google.protobuf.json_format import MessageToJson, Parse
from google.protobuf.message_factory import GetMessageClass

from registry_api import registry_pb2 as api
from registry_api import registry_pb2_grpc as rpc


def main():
    methods = api.DESCRIPTOR.services_by_name["AgentRegistry"].methods_by_name
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("method", choices=list(methods))
    method = parser.parse_args().method
    request = Parse(sys.stdin.read(), GetMessageClass(methods[method].input_type)())
    socket = Path(os.getenv("AGENT_REGISTRY_SOCKET", "run/agent-registry.sock")).resolve()
    with grpc.insecure_channel("unix:" + str(socket)) as channel:
        try:
            reply = getattr(rpc.AgentRegistryStub(channel), method)(request, timeout=5)
        except grpc.RpcError as error:
            sys.exit(f"{error.code().name}: {error.details()}")
        print(MessageToJson(reply, preserving_proto_field_name=True))


if __name__ == "__main__":
    main()
