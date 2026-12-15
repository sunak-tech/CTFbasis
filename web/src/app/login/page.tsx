"use client";

import { useEffect, useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { fetchAuthConfig, getRole, login, type AuthConfig } from "@/lib/auth";

export default function LoginPage() {
  const router = useRouter();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [authConfig, setAuthConfig] = useState<AuthConfig | null>(null);
  const [configError, setConfigError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    fetchAuthConfig()
      .then((cfg) => {
        if (!cancelled) {
          setAuthConfig(cfg);
          setConfigError(null);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setConfigError("認証設定の取得に失敗しました。しばらく待ってから再読み込みしてください。");
        }
      });
    return () => {
      cancelled = true;
    };
  }, []);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setSubmitting(true);
    try {
      await login(username, password);
      const role = getRole();
      if (role === "admin") {
        router.push("/admin");
      } else if (role === "author") {
        router.push("/author/challenges");
      } else {
        router.push("/challenges");
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "ログインに失敗しました");
    } finally {
      setSubmitting(false);
    }
  }

  if (configError) {
    return (
      <div className="flex flex-1 items-center justify-center p-8">
        <div className="w-full max-w-sm space-y-4 rounded-lg border border-black/10 p-6 text-center dark:border-white/15">
          <h1 className="text-xl font-semibold">CTFbasis ログイン</h1>
          <p className="text-sm text-red-600 dark:text-red-400">{configError}</p>
        </div>
      </div>
    );
  }

  if (authConfig === null) {
    return (
      <div className="flex flex-1 items-center justify-center p-8">
        <p className="text-sm text-black/60 dark:text-white/60">読み込み中...</p>
      </div>
    );
  }

  if (!authConfig.allow_password_login) {
    return (
      <div className="flex flex-1 items-center justify-center p-8">
        <div className="w-full max-w-sm space-y-4 rounded-lg border border-black/10 p-6 text-center dark:border-white/15">
          <h1 className="text-xl font-semibold">CTFbasis ログイン</h1>
          <p className="text-sm text-black/70 dark:text-white/70">
            参加者は CTFd のナビバー（Instances）または問題ページのリンクからログインしてください。
          </p>
        </div>
      </div>
    );
  }

  const heading =
    authConfig.is_admin_host && !authConfig.allow_self_register
      ? "運営・作問者ログイン"
      : "CTFbasis ログイン";

  return (
    <div className="flex flex-1 items-center justify-center p-8">
      <form
        onSubmit={handleSubmit}
        className="w-full max-w-sm space-y-4 rounded-lg border border-black/10 p-6 dark:border-white/15"
      >
        <h1 className="text-xl font-semibold">{heading}</h1>

        <div className="space-y-1">
          <label htmlFor="username" className="text-sm font-medium">
            ユーザー名
          </label>
          <input
            id="username"
            type="text"
            required
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            className="w-full rounded border border-black/15 px-3 py-2 dark:border-white/20 dark:bg-black"
          />
        </div>

        <div className="space-y-1">
          <label htmlFor="password" className="text-sm font-medium">
            パスワード
          </label>
          <input
            id="password"
            type="password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            className="w-full rounded border border-black/15 px-3 py-2 dark:border-white/20 dark:bg-black"
          />
        </div>

        {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

        <button
          type="submit"
          disabled={submitting}
          className="w-full rounded bg-foreground px-4 py-2 text-background disabled:opacity-50"
        >
          {submitting ? "ログイン中..." : "ログイン"}
        </button>

        {authConfig.allow_self_register && (
          <p className="text-center text-sm text-black/60 dark:text-white/60">
            アカウントをお持ちでない方は
            <Link href="/register" className="text-blue-600 underline dark:text-blue-400">
              こちら
            </Link>
          </p>
        )}
      </form>
    </div>
  );
}
