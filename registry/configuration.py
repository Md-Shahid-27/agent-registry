"""Agent policy, model catalog and persisted defaults."""

import os
import re

import grpc

from registry_api import registry_pb2 as api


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


def normalize(config):
    """Materialize defaults before persisting so each version is self-contained."""
    cfg = api.Configuration()
    cfg.CopyFrom(config)
    cfg.max_steps = cfg.max_steps or 10
    cfg.timeout_seconds = cfg.timeout_seconds or 110
    cfg.max_completion_tokens = cfg.max_completion_tokens or 2048
    cfg.max_task_chars = cfg.max_task_chars or 8000
    cfg.tool_output_chars = cfg.tool_output_chars or 12000
    validate(cfg)
    return cfg


def models():
    return sorted({m.strip() for m in os.getenv("AGENT_MODELS", "").split(",") if m.strip()})


def validate(config):
    require(config.system_prompt.strip() and len(config.system_prompt) <= 16000, "Invalid prompt")
    require(re.fullmatch(r"[A-Za-z0-9_./:-]{1,128}", config.model), "Invalid model")
    catalog = models()
    require(not catalog or config.model in catalog, "Unknown model")
    require(1 <= config.max_steps <= 100 and 1 <= config.timeout_seconds <= 3600, "Invalid budget")
    require(1 <= config.max_completion_tokens <= 1000000, "Invalid token budget")
    require(
        1 <= config.max_task_chars <= 1000000 and 1 <= config.tool_output_chars <= 65536,
        "Invalid text limits",
    )
    for key, low, high in [
        ("temperature", 0, 2),
        ("top_p", 0, 1),
        ("frequency_penalty", -2, 2),
        ("presence_penalty", -2, 2),
    ]:
        if config.HasField(key):
            require(low <= getattr(config, key) <= high, f"Invalid {key}")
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
