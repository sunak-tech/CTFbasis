"use client";

import { useEffect, useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { AuthError, fetchAuthConfig, register } from "@/lib/auth";

const SELF_REGISTER_DISABLED_MESSAGE =
  "現在、新規アカウント登録は無効化されています（CTFd 経由でログインしてください）";

export default function RegisterPage() {
  const router = useRouter();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [allowSelfRegister, setAllowSelfRegister] = useState<boolean | null>(null);

  useEffect(() => {
    let cancelled = false;
    fetchAuthConfig()
      .then((cfg) => {
        if (!cancelled) setAllowSelfRegister(cfg.allow_self_register);
      })
      .catch(() => {
        if (!cancelled) setAllowSelfRegister(true);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (password !== confirmPassword) {
      setError("パスワードが一致しません");
      return;
    }
    setSubmitting(true);
    try {
      await register(username, password);
      router.push("/challenges");
    } catch (err) {
      if (err instanceof AuthError && err.status === 403) {
        setError(SELF_REGISTER_DISABLED_MESSAGE);
      } else {
        setError(err instanceof Error ? err.message : "登録に失敗しました");
      }
    } finally {
      setSubmitting(false);
    }
  }

  if (allowSelfRegister === null) {
    return (
      <div className="flex flex-1 items-center justify-center p-8">
        <p className="text-sm text-black/60 dark:text-white/60">読み込み中...</p>
      </div>
    );
  }

  if (allowSelfRegister === false) {
    return (
      <div className="flex flex-1 items-center justify-center p-8">
        <div className="w-full max-w-sm space-y-4 rounded-lg border border-black/10 p-6 text-center dark:border-white/15">
          <h1 className="text-xl font-semibold">CTFbasis 新規登録</h1>
          <p className="text-sm text-black/70 dark:text-white/70">
            {SELF_REGISTER_DISABLED_MESSAGE}
          </p>
          <p className="text-sm">
            <Link href="/login" className="text-blue-600 underline dark:text-blue-400">
              ログインページへ戻る
            </Link>
          </p>
        </div>
      </div>
    );
  }

  return (
    <div className="flex flex-1 items-center justify-center p-8">
      <form
        onSubmit={handleSubmit}
        className="w-full max-w-sm space-y-4 rounded-lg border border-black/10 p-6 dark:border-white/15"
      >
        <h1 className="text-xl font-semibold">CTFbasis 新規登録</h1>
        <p className="text-sm text-black/60 dark:text-white/60">
          登録すると player として利用できます。author権限が必要な場合は運営に連絡してください。
        </p>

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

        <div className="space-y-1">
          <label htmlFor="confirmPassword" className="text-sm font-medium">
            パスワード（確認）
          </label>
          <input
            id="confirmPassword"
            type="password"
            required
            value={confirmPassword}
            onChange={(e) => setConfirmPassword(e.target.value)}
            className="w-full rounded border border-black/15 px-3 py-2 dark:border-white/20 dark:bg-black"
          />
        </div>

        {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

        <button
          type="submit"
          disabled={submitting}
          className="w-full rounded bg-foreground px-4 py-2 text-background disabled:opacity-50"
        >
          {submitting ? "登録中..." : "登録"}
        </button>

        <p className="text-center text-sm text-black/60 dark:text-white/60">
          既にアカウントをお持ちの方は
          <Link href="/login" className="text-blue-600 underline dark:text-blue-400">
            こちら
          </Link>
        </p>
      </form>
    </div>
  );
}
