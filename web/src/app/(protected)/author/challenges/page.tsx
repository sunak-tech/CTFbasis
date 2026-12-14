"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { apiFetch, ApiError } from "@/lib/api-client";
import { copyToClipboard, ctfdDeepLinkMarkdown } from "@/lib/clipboard";
import { toChallenge, type ApiChallenge, type Challenge } from "@/lib/types";

export default function AuthorChallengesPage() {
  const [challenges, setChallenges] = useState<Challenge[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [copiedId, setCopiedId] = useState<string | null>(null);

  async function handleCopyMarkdown(challengeId: string) {
    const ok = await copyToClipboard(ctfdDeepLinkMarkdown(challengeId));
    if (!ok) return;
    setCopiedId(challengeId);
    window.setTimeout(() => {
      setCopiedId((prev) => (prev === challengeId ? null : prev));
    }, 2000);
  }

  const load = useCallback(async () => {
    setError(null);
    setLoading(true);
    try {
      const raw = await apiFetch<ApiChallenge[]>("/api/author/challenges");
      setChallenges(raw.map(toChallenge));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "問題一覧の取得に失敗しました");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  return (
    <div className="mx-auto max-w-4xl space-y-6">
      <div className="flex items-center justify-between gap-4">
        <h1 className="text-2xl font-semibold">Author: Challenges</h1>
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={load}
            disabled={loading}
            className="rounded border border-black/15 px-3 py-2 text-sm disabled:opacity-50 dark:border-white/20"
          >
            {loading ? "更新中..." : "更新"}
          </button>
          <Link
            href="/author/challenges/new"
            className="rounded bg-foreground px-4 py-2 text-sm text-background"
          >
            新規作成
          </Link>
        </div>
      </div>

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

      {loading && challenges.length === 0 ? (
        <p className="text-sm text-black/60 dark:text-white/60">読み込み中...</p>
      ) : challenges.length === 0 ? (
        <div className="rounded-lg border border-black/10 p-6 text-center text-sm text-black/60 dark:border-white/15 dark:text-white/60">
          作成した問題はまだありません。「新規作成」から追加してください。
        </div>
      ) : (
        <div className="space-y-3">
          {challenges.map((c) => (
            <div
              key={c.id}
              className="flex flex-wrap items-center justify-between gap-4 rounded-lg border border-black/10 p-4 dark:border-white/15"
            >
              <div className="space-y-1">
                <div className="flex items-center gap-2">
                  <h2 className="font-medium">{c.title}</h2>
                  <span
                    className={`rounded px-2 py-0.5 text-xs font-medium ${
                      c.published
                        ? "bg-green-100 text-green-800 dark:bg-green-900/40 dark:text-green-300"
                        : "bg-gray-100 text-gray-700 dark:bg-gray-800 dark:text-gray-300"
                    }`}
                  >
                    {c.published ? "公開中" : "下書き"}
                  </span>
                </div>
                <p className="text-xs text-black/60 dark:text-white/60">
                  {c.category} / {c.difficulty} / {c.type} ・{" "}
                  {c.image
                    ? `image設定済 (port: ${c.internalPort ?? "-"})`
                    : "image未設定"}
                </p>
              </div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => handleCopyMarkdown(c.id)}
                  className="rounded border border-black/15 px-3 py-1.5 text-sm hover:bg-black/5 dark:border-white/20 dark:hover:bg-white/10"
                >
                  {copiedId === c.id ? "コピー済み" : "CTFdリンクコピー"}
                </button>
                <Link
                  href={`/author/challenges/${c.id}`}
                  className="rounded border border-black/15 px-3 py-1.5 text-sm hover:bg-black/5 dark:border-white/20 dark:hover:bg-white/10"
                >
                  編集・管理
                </Link>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
