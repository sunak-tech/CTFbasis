"use client";

// TODO: バックエンドの db/queries/challenges.sql には ListChallengesByAuthor
// が既に存在するが、どのハンドラからも呼ばれていない（未公開API）。
// GET /api/author/challenges のような一覧エンドポイントをバックエンド側で
// 追加すれば、この画面はID手動入力ではなく一覧表示に置き換えられる
// （別タスク。今回はバックエンドへのエンドポイント追加はスコープ外）。

import { useState, type FormEvent } from "react";
import Link from "next/link";
import { apiFetch, ApiError } from "@/lib/api-client";
import { toChallenge, type ApiChallenge, type Challenge } from "@/lib/types";

export default function AuthorChallengesPage() {
  const [challengeId, setChallengeId] = useState("");
  const [challenge, setChallenge] = useState<Challenge | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);

  async function handleLookup(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setChallenge(null);
    setLoading(true);
    try {
      const raw = await apiFetch<ApiChallenge>(`/api/challenges/${challengeId}`);
      setChallenge(toChallenge(raw));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "取得に失敗しました");
    } finally {
      setLoading(false);
    }
  }

  return (
    <div className="mx-auto max-w-2xl space-y-6">
      <div className="flex items-center justify-between">
        <h1 className="text-2xl font-semibold">Author: Challenges</h1>
        <Link
          href="/author/challenges/new"
          className="rounded bg-foreground px-4 py-2 text-sm text-background"
        >
          新規作成
        </Link>
      </div>

      <p className="text-sm text-black/60 dark:text-white/60">
        自分のchallenge一覧APIが未実装のため、現状はchallenge IDを直接指定して確認する簡易実装です。
      </p>

      <form onSubmit={handleLookup} className="flex gap-2">
        <input
          value={challengeId}
          onChange={(e) => setChallengeId(e.target.value)}
          placeholder="challenge ID"
          required
          className="flex-1 rounded border border-black/15 px-3 py-2 text-sm dark:border-white/20 dark:bg-black"
        />
        <button
          type="submit"
          disabled={loading}
          className="rounded border border-black/15 px-4 py-2 text-sm disabled:opacity-50 dark:border-white/20"
        >
          {loading ? "検索中..." : "確認"}
        </button>
      </form>

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

      {challenge && (
        <div className="rounded-lg border border-black/10 p-4 dark:border-white/15">
          <div className="flex items-center justify-between">
            <h2 className="font-medium">{challenge.title}</h2>
            <span className="text-xs">{challenge.published ? "公開中" : "下書き"}</span>
          </div>
          <p className="mt-1 text-sm text-black/60 dark:text-white/60">
            {challenge.category} / {challenge.difficulty} / {challenge.type}
          </p>
          <Link
            href={`/author/challenges/${challenge.id}`}
            className="mt-3 inline-block text-sm text-blue-600 underline dark:text-blue-400"
          >
            編集する
          </Link>
        </div>
      )}
    </div>
  );
}
