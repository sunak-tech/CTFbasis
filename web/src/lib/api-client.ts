import { getAccessToken, refreshTokens, clearTokens } from "./auth";

const API_BASE_URL = process.env.NEXT_PUBLIC_API_BASE_URL ?? "";

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
    this.name = "ApiError";
  }
}

interface ApiFetchOptions extends Omit<RequestInit, "body"> {
  body?: unknown;
  // multipart/form-data 等、JSON化しないボディをそのまま渡したい場合に使う。
  rawBody?: BodyInit;
  skipAuth?: boolean;
}

async function parseErrorMessage(res: Response): Promise<string> {
  try {
    const body = await res.json();
    // respondServiceError (api/internal/handler/helper.go) は
    // {"message": "..."} の形で返す。
    if (typeof body?.message === "string") return body.message;
  } catch {
    // JSONでなければ無視
  }
  return `request failed with status ${res.status}`;
}

async function doFetch(path: string, opts: ApiFetchOptions): Promise<Response> {
  const { body: jsonBody, rawBody, skipAuth, ...fetchOpts } = opts;
  const headers = new Headers(fetchOpts.headers);
  if (!skipAuth) {
    const token = getAccessToken();
    if (token) headers.set("Authorization", `Bearer ${token}`);
  }

  let body: BodyInit | undefined;
  if (rawBody !== undefined) {
    body = rawBody;
  } else if (jsonBody !== undefined) {
    headers.set("Content-Type", "application/json");
    body = JSON.stringify(jsonBody);
  }

  return fetch(`${API_BASE_URL}${path}`, {
    ...fetchOpts,
    credentials: "include",
    headers,
    body,
  });
}

// apiFetch は Authorization ヘッダを付与してリクエストし、401（トークン無効/
// 期限切れ）を検知したら /api/auth/refresh を1回だけ試行してリトライする。
// トークンが無い場合自体は echo-jwt のデフォルトで400になる（401ではない）。
export async function apiFetch<T>(path: string, opts: ApiFetchOptions = {}): Promise<T> {
  let res = await doFetch(path, opts);

  if (res.status === 401 && !opts.skipAuth) {
    const refreshed = await refreshTokens();
    if (refreshed) {
      res = await doFetch(path, opts);
    } else {
      clearTokens();
      if (typeof window !== "undefined") window.location.href = "/login";
      throw new ApiError(401, "認証が切れました。再度ログインしてください。");
    }
  }

  if (!res.ok) {
    throw new ApiError(res.status, await parseErrorMessage(res));
  }

  if (res.status === 204) {
    return undefined as T;
  }
  return (await res.json()) as T;
}
