"use client";

import { useEffect, useState } from "react";
import { apiFetch, ApiError } from "@/lib/api-client";
import { toChallenge, type ApiChallenge, type Challenge } from "@/lib/types";
import { ChallengeCard } from "@/components/ChallengeCard";

export default function ChallengesPage() {
  const [challenges, setChallenges] = useState<Challenge[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    apiFetch<ApiChallenge[] | null>("/api/challenges")
      .then((raw) => setChallenges((raw ?? []).map(toChallenge)))
      .catch((err) => setError(err instanceof ApiError ? err.message : "取得に失敗しました"));
  }, []);

  return (
    <div className="mx-auto max-w-4xl space-y-4">
      <h1 className="text-2xl font-semibold">Challenges</h1>
      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
      {!challenges && !error && <p>読み込み中...</p>}
      {challenges && challenges.length === 0 && <p>公開中のchallengeはありません。</p>}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        {challenges?.map((c) => (
          <ChallengeCard key={c.id} challenge={c} />
        ))}
      </div>
    </div>
  );
}
