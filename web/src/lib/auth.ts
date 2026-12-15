import { clearKnownInstances } from "./instance-tracker";
import type { AccessTokenResponse, AuthConfig } from "./types";

export type { AuthConfig };

const ACCESS_TOKEN_KEY = "ctfbasis_access_token";

const API_BASE_URL = process.env.NEXT_PUBLIC_API_BASE_URL ?? "";

let refreshInFlight: Promise<boolean> | null = null;

export class AuthError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
    this.name = "AuthError";
  }
}

interface JwtClaims {
  user_id: string;
  role: string;
  exp?: number;
}

// JWTペイロードをbase64url decodeするだけの最小実装（署名検証はしない。
// サーバー側の検証は API 側が担う）。
function decodeJwtPayload(token: string): JwtClaims | null {
  const parts = token.split(".");
  if (parts.length !== 3) return null;
  try {
    const base64 = parts[1].replace(/-/g, "+").replace(/_/g, "/");
    const padded = base64.padEnd(base64.length + ((4 - (base64.length % 4)) % 4), "=");
    const json = decodeURIComponent(
      atob(padded)
        .split("")
        .map((c) => "%" + c.charCodeAt(0).toString(16).padStart(2, "0"))
        .join(""),
    );
    return JSON.parse(json) as JwtClaims;
  } catch {
    return null;
  }
}

export function saveAccessToken(accessToken: string): void {
  if (typeof window === "undefined") return;
  localStorage.setItem(ACCESS_TOKEN_KEY, accessToken);
}

export function getAccessToken(): string | null {
  if (typeof window === "undefined") return null;
  return localStorage.getItem(ACCESS_TOKEN_KEY);
}

export function clearTokens(): void {
  if (typeof window === "undefined") return;
  localStorage.removeItem(ACCESS_TOKEN_KEY);
}

export function getRole(): string | null {
  const token = getAccessToken();
  if (!token) return null;
  return decodeJwtPayload(token)?.role ?? null;
}

export function getUserID(): string | null {
  const token = getAccessToken();
  if (!token) return null;
  return decodeJwtPayload(token)?.user_id ?? null;
}

export function isAuthenticated(): boolean {
  const token = getAccessToken();
  if (!token) return false;
  const claims = decodeJwtPayload(token);
  if (!claims || typeof claims.exp !== "number" || !Number.isFinite(claims.exp)) {
    return false;
  }
  return claims.exp * 1000 > Date.now();
}

export async function fetchAuthConfig(): Promise<AuthConfig> {
  const res = await fetch(`${API_BASE_URL}/api/auth/config`, {
    credentials: "include",
  });
  if (!res.ok) {
    throw new AuthError(res.status, "認証設定の取得に失敗しました");
  }
  const raw = (await res.json()) as Partial<AuthConfig>;
  return {
    allow_self_register:
      typeof raw.allow_self_register === "boolean" ? raw.allow_self_register : false,
    allow_password_login:
      typeof raw.allow_password_login === "boolean" ? raw.allow_password_login : true,
    is_admin_host: typeof raw.is_admin_host === "boolean" ? raw.is_admin_host : true,
  };
}

export async function login(username: string, password: string): Promise<void> {
  const res = await fetch(`${API_BASE_URL}/api/auth/login`, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ username, password }),
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new AuthError(res.status, body.message ?? "ログインに失敗しました");
  }
  const data = (await res.json()) as AccessTokenResponse;
  saveAccessToken(data.access_token);
}

export async function register(username: string, password: string): Promise<void> {
  const res = await fetch(`${API_BASE_URL}/api/auth/register`, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ username, password }),
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new AuthError(res.status, body.message ?? "登録に失敗しました");
  }
  const data = (await res.json()) as AccessTokenResponse;
  saveAccessToken(data.access_token);
}

export interface CTFdSSOParams {
  ctfd_user_id: number;
  username: string;
  timestamp: number;
  nonce: string;
  signature: string;
}

// CTFd側プラグイン(別実装、docs/ctfd-sso-contract.md参照)が発行した署名付き
// パラメータを検証してもらい、成功すればアクセストークンを保存する
// （リフレッシュトークンは HttpOnly Cookie として自動保存される）。
export async function loginWithCTFdSSO(params: CTFdSSOParams): Promise<void> {
  const res = await fetch(`${API_BASE_URL}/api/auth/sso/ctfd`, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(params),
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new AuthError(res.status, body.message ?? "CTFd連携でのログインに失敗しました");
  }
  const data = (await res.json()) as AccessTokenResponse;
  saveAccessToken(data.access_token);
}

export async function logout(): Promise<void> {
  try {
    await fetch(`${API_BASE_URL}/api/auth/logout`, {
      method: "POST",
      credentials: "include",
    });
  } catch {
    // best-effort: 通信エラーでもローカル状態を消去してログイン画面へ遷移する
  } finally {
    clearTokens();
    clearKnownInstances();
    if (typeof window !== "undefined") {
      window.location.href = "/login";
    }
  }
}

// api-client.ts の401リトライや保護レイアウトから呼ばれる。HttpOnly Cookie に
// 格納された refresh_token を使って新しい access_token を取得・保存する。
// 同時発火時は single-flight で1リクエストにまとめる。
export function refreshTokens(): Promise<boolean> {
  if (refreshInFlight) {
    return refreshInFlight;
  }

  refreshInFlight = (async () => {
    try {
      const res = await fetch(`${API_BASE_URL}/api/auth/refresh`, {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({}),
      });
      if (!res.ok) {
        clearTokens();
        return false;
      }
      const data = (await res.json()) as AccessTokenResponse;
      if (!data?.access_token) {
        clearTokens();
        return false;
      }
      saveAccessToken(data.access_token);
      return true;
    } catch {
      return false;
    }
  })().finally(() => {
    refreshInFlight = null;
  });

  return refreshInFlight;
}
