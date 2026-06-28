from pydantic_settings import BaseSettings
from typing import List


class Settings(BaseSettings):
    DEBUG: bool = False

    # Domain
    BASE_DOMAIN: str = "challs.example.com"

    # Database
    POSTGRES_HOST: str
    POSTGRES_PORT: int = 5432
    POSTGRES_DB: str
    POSTGRES_USER: str
    POSTGRES_PASSWORD: str

    @property
    def DATABASE_URL(self) -> str:
        return (
            f"postgresql+asyncpg://{self.POSTGRES_USER}:{self.POSTGRES_PASSWORD}"
            f"@{self.POSTGRES_HOST}:{self.POSTGRES_PORT}/{self.POSTGRES_DB}"
        )

    # Redis
    REDIS_URL: str = "redis://localhost:6379"

    # JWT
    JWT_SECRET: str
    JWT_ALGORITHM: str = "HS256"
    JWT_EXPIRE_MINUTES: int = 1440

    # Registry
    REGISTRY_URL: str = "registry.ctf-system.svc.cluster.local:5000"

    # Kubernetes
    KUBECONFIG: str = "/etc/rancher/k3s/k3s.yaml"
    IN_CLUSTER: bool = False   # k8s Pod 内から動かす場合は True

    # Instance settings
    DEFAULT_TTL_SECONDS: int = 1800
    MAX_INSTANCES_PER_USER: int = 3
    TCP_PORT_RANGE_START: int = 30000
    TCP_PORT_RANGE_END: int = 31000
    SSH_PORT_RANGE_START: int = 32000
    SSH_PORT_RANGE_END: int = 32767

    # Internal
    INTERNAL_API_TOKEN: str = "changeme"
    ALLOWED_ORIGINS: List[str] = ["http://localhost:5173"]

    class Config:
        env_file = ".env"


settings = Settings()
