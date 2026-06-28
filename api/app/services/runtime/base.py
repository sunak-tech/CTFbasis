from abc import ABC, abstractmethod
from dataclasses import dataclass
from typing import Optional


@dataclass
class SpawnRequest:
    instance_id: str
    user_id: str
    challenge_id: str
    image: str
    internal_port: int
    ttl_seconds: int
    env_vars: dict = None
    resource_cpu: str = "500m"
    resource_memory: str = "256Mi"


@dataclass
class ConnectionInfo:
    """プレイヤーへ表示する接続情報"""
    type: str                        # "url" | "tcp" | "ssh"
    url: Optional[str] = None        # Web 用
    host: Optional[str] = None       # TCP / SSH 用
    port: Optional[int] = None
    username: Optional[str] = None   # SSH 用
    password: Optional[str] = None   # SSH 用（起動後に更新）
    command: Optional[str] = None    # 表示用コマンド例


@dataclass
class InstanceStatus:
    instance_id: str
    phase: str                       # "creating" | "running" | "failed" | "terminating"
    ready: bool
    connection: Optional[ConnectionInfo] = None


class RuntimeDriver(ABC):
    """チャレンジタイプごとのランタイム抽象基底クラス"""

    @abstractmethod
    async def spawn(self, req: SpawnRequest) -> ConnectionInfo:
        """インスタンスを起動して接続情報を返す"""
        ...

    @abstractmethod
    async def destroy(self, instance_id: str) -> None:
        """インスタンスを破棄する"""
        ...

    @abstractmethod
    async def status(self, instance_id: str) -> InstanceStatus:
        """現在の状態を返す"""
        ...

    @abstractmethod
    async def restart(self, instance_id: str) -> None:
        """インスタンスを再起動する"""
        ...
