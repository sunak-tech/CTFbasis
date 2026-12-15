// バックエンドの sqlc.Challenge / sqlc.Instance は database/sql.NullString /
// NullInt32 をそのまま {"String": "...", "Valid": bool} の形で JSON 化する
// (docs/727deployrecord.md に既知の問題として記録済み)。
// Api* 型は生のレスポンス形、平坦な型（Challenge/Instance）に変換してから
// アプリ側で使う。

export type ApiNullString = { String: string; Valid: boolean };
export type ApiNullInt32 = { Int32: number; Valid: boolean };

function unwrapString(v: ApiNullString | null | undefined): string | undefined {
  return v?.Valid ? v.String : undefined;
}

function unwrapInt(v: ApiNullInt32 | null | undefined): number | undefined {
  return v?.Valid ? v.Int32 : undefined;
}

export const CHALLENGE_TYPES = [
  "web_shared",
  "web_private",
  "pwn",
  "ssh",
  "boot2root",
] as const;
export type ChallengeType = (typeof CHALLENGE_TYPES)[number];

export const DIFFICULTIES = ["easy", "medium", "hard", "insane"] as const;
export type Difficulty = (typeof DIFFICULTIES)[number];

export const RUNTIME_CLASSES = ["", "gvisor", "runc", "kata"] as const;
export type RuntimeClass = (typeof RUNTIME_CLASSES)[number];

export interface ApiChallenge {
  id: string;
  title: string;
  description: string;
  category: string;
  difficulty: string;
  author_id: string;
  type: string;
  image: ApiNullString | null;
  internal_port: ApiNullInt32 | null;
  compose_hash: ApiNullString | null;
  resource_cpu: string;
  resource_memory: string;
  ttl_seconds: number;
  published: boolean;
  runtime_class: string;
  shared_url?: string;
  created_at: string;
  updated_at: string;
}

export interface Challenge {
  id: string;
  title: string;
  description: string;
  category: string;
  difficulty: string;
  authorId: string;
  type: string;
  image?: string;
  internalPort?: number;
  composeHash?: string;
  resourceCpu: string;
  resourceMemory: string;
  ttlSeconds: number;
  published: boolean;
  runtimeClass: string;
  sharedUrl?: string;
  createdAt: string;
  updatedAt: string;
}

export function toChallenge(raw: ApiChallenge): Challenge {
  return {
    id: raw.id,
    title: raw.title,
    description: raw.description,
    category: raw.category,
    difficulty: raw.difficulty,
    authorId: raw.author_id,
    type: raw.type,
    image: unwrapString(raw.image),
    internalPort: unwrapInt(raw.internal_port),
    composeHash: unwrapString(raw.compose_hash),
    resourceCpu: raw.resource_cpu,
    resourceMemory: raw.resource_memory,
    ttlSeconds: raw.ttl_seconds,
    published: raw.published,
    runtimeClass: raw.runtime_class ?? "",
    sharedUrl: raw.shared_url || undefined,
    createdAt: raw.created_at,
    updatedAt: raw.updated_at,
  };
}

// InstanceView (GetInstance のレスポンス) の ssh_username/ssh_password は
// Go 側の素の string フィールド (omitempty) なので Null ラッパーではない。
export interface ApiInstance {
  id: string;
  challenge_id: string;
  user_id: string;
  phase: string;
  conn_type: ApiNullString | null;
  conn_url: ApiNullString | null;
  conn_host: ApiNullString | null;
  conn_port: ApiNullInt32 | null;
  ssh_username?: string;
  ssh_password?: string;
  expires_at: string;
  created_at: string;
}

export type ConnType = "url" | "tcp" | "ssh";

export interface Instance {
  id: string;
  challengeId: string;
  userId: string;
  phase: string;
  connType?: ConnType;
  connUrl?: string;
  connHost?: string;
  connPort?: number;
  sshUsername?: string;
  sshPassword?: string;
  expiresAt: string;
  createdAt: string;
}

export function toInstance(raw: ApiInstance): Instance {
  return {
    id: raw.id,
    challengeId: raw.challenge_id,
    userId: raw.user_id,
    phase: raw.phase,
    connType: unwrapString(raw.conn_type) as ConnType | undefined,
    connUrl: unwrapString(raw.conn_url),
    connHost: unwrapString(raw.conn_host),
    connPort: unwrapInt(raw.conn_port),
    sshUsername: raw.ssh_username,
    sshPassword: raw.ssh_password,
    expiresAt: raw.expires_at,
    createdAt: raw.created_at,
  };
}

export interface AccessTokenResponse {
  access_token: string;
}

export interface AuthConfig {
  allow_self_register: boolean;
  allow_password_login: boolean;
  is_admin_host: boolean;
}

export interface CreateChallengeRequest {
  title: string;
  description: string;
  category: string;
  difficulty: string;
  type: string;
  runtime_class?: RuntimeClass;
}

export interface UpdateChallengeRequest {
  title?: string;
  resource_cpu?: string;
  resource_memory?: string;
  ttl_seconds?: number;
  runtime_class?: string;
}

export const USER_ROLES = ["player", "author", "admin"] as const;
export type UserRole = (typeof USER_ROLES)[number];

export interface AdminUser {
  id: string;
  username: string;
  role: UserRole;
  created_at: string;
}

export interface AdminStats {
  total_users: number;
  challenges_published: number;
  challenges_draft: number;
  running_instances: number;
  instances_by_type: Record<string, number>;
}

export interface AdminCleanupResponse {
  destroyed: number;
  errors?: string;
}
