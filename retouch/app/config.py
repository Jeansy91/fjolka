"""Runtime configuration, read from FJOLKA_RETOUCH_* environment variables."""

from __future__ import annotations

import os
from dataclasses import dataclass

# lama_fp32.onnx from Carve/LaMa-ONNX (Apache-2.0).
DEFAULT_MODEL_URL = "https://huggingface.co/Carve/LaMa-ONNX/resolve/main/lama_fp32.onnx"
DEFAULT_MODEL_SHA256 = "1faef5301d78db7dda502fe59966957ec4b79dd64e16f03ed96913c7a4eb68d6"
MODEL_FILE = "lama_fp32.onnx"
MODEL_NAME = "lama-fp32"
MAX_BODY_BYTES = 20 * 1024 * 1024
MAX_PIXELS = 40_000_000
MAX_EDGE = 8000
REQUEST_TIMEOUT = 30


@dataclass(frozen=True)
class Config:
    listen_host: str
    listen_port: int
    model_dir: str
    model_url: str
    model_sha256: str
    threads: int
    detect_threshold: float
    max_concurrent: int = 2

    @property
    def model_path(self) -> str:
        return os.path.join(self.model_dir, MODEL_FILE)


def load() -> Config:
    env = os.environ
    addr = env.get("FJOLKA_RETOUCH_LISTEN", ":8091")
    host, _, port = addr.rpartition(":")
    return Config(
        listen_host=host,
        listen_port=int(port),
        model_dir=env.get("FJOLKA_RETOUCH_MODEL_DIR", "/models"),
        model_url=env.get("FJOLKA_RETOUCH_MODEL_URL", DEFAULT_MODEL_URL),
        model_sha256=env.get("FJOLKA_RETOUCH_MODEL_SHA256", DEFAULT_MODEL_SHA256).lower(),
        threads=int(env.get("FJOLKA_RETOUCH_THREADS", "0")) or (os.cpu_count() or 1),
        detect_threshold=float(env.get("FJOLKA_RETOUCH_DETECT_THRESHOLD", "0.6")),
        max_concurrent=max(1, int(env.get("FJOLKA_RETOUCH_MAX_CONCURRENT", "2"))),
    )
