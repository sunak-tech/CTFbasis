import type { TokenPair } from "./types";

const ACCESS_TOKEN_KEY = "ctfbasis_access_token";
const REFRESH_TOKEN_KEY = "ctfbasis_refresh_token";

const API_BASE_URL = process.env.NEXT_PUBLIC_API_BASE_URL ?? "";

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
        .join("")
    );
    return JSON.parse(json) as JwtClaims;
  } catch {
    return null;
  }
}

export function saveTokens(pair: TokenPair): void {
  localStorage.setItem(ACCESS_TOKEN_KEY, pair.access_token);
  localStorage.setItem(REFRESH_TOKEN_KEY, pair.refresh_token);
}

export function getAccessToken(): string | null {
  if (typeof window === "undefined") return null;
  return localStorage.getItem(ACCESS_TOKEN_KEY);
}

export function getRefreshToken(): string | null {
  if (typeof window === "undefined") return null;
  return localStorage.getItem(REFRESH_TOKEN_KEY);
}

export function clearTokens(): void {
  localStorage.removeItem(ACCESS_TOKEN_KEY);
  localStorage.removeItem(REFRESH_TOKEN_KEY);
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
  return getAccessToken() !== null;
}

export async function login(username: string, password: string): Promise<void> {
  const res = await fetch(`${API_BASE_URL}/api/auth/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ username, password }),
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new Error(body.message ?? "ログインに失敗しました");
  }
  const pair = (await res.json()) as TokenPair;
  saveTokens(pair);
}

export async function register(username: string, password: string): Promise<void> {
  const res = await fetch(`${API_BASE_URL}/api/auth/register`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ username, password }),
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new Error(body.message ?? "登録に失敗しました");
  }
  const pair = (await res.json()) as TokenPair;
  saveTokens(pair);
}

export interface CTFdSSOParams {
  ctfd_user_id: number;
  username: string;
  timestamp: number;
  signature: string;
}

// CTFd側プラグイン(別実装、docs/ctfd-sso-contract.md参照)が発行した署名付き
// パラメータを検証してもらい、成功すればトークンペアを保存する。
export async function loginWithCTFdSSO(params: CTFdSSOParams): Promise<void> {
  const res = await fetch(`${API_BASE_URL}/api/auth/sso/ctfd`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(params),
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new Error(body.message ?? "CTFd連携でのログインに失敗しました");
  }
  const pair = (await res.json()) as TokenPair;
  saveTokens(pair);
}

export function logout(): void {
  clearTokens();
  window.location.href = "/login";
}

// api-client.ts の401リトライから呼ばれる。refresh_token を使って新しい
// トークンペアを取得し保存する。失敗したらトークンを破棄する。
export async function refreshTokens(): Promise<boolean> {
  const refreshToken = getRefreshToken();
  if (!refreshToken) return false;

  const res = await fetch(`${API_BASE_URL}/api/auth/refresh`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ refresh_token: refreshToken }),
  });
  if (!res.ok) {
    clearTokens();
    return false;
  }
  const pair = (await res.json()) as TokenPair;
  saveTokens(pair);
  return true;
}
