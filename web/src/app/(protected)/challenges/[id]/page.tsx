"use client";

import { use, useEffect, useState } from "react";
import { apiFetch, ApiError } from "@/lib/api-client";
import { toChallenge, toInstance, type ApiChallenge, type ApiInstance, type Challenge, type Instance } from "@/lib/types";
import { ConnectionInfo } from "@/components/ConnectionInfo";
import { InstanceStatusBadge } from "@/components/InstanceStatusBadge";
import { rememberInstance } from "@/lib/instance-tracker";

export default function ChallengeDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = use(params);

  const [challenge, setChallenge] = useState<Challenge | null>(null);
  const [instance, setInstance] = useState<Instance | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [spawning, setSpawning] = useState(false);

  useEffect(() => {
    apiFetch<ApiChallenge>(`/api/challenges/${id}`)
      .then((raw) => setChallenge(toChallenge(raw)))
      .catch((err) => setError(err instanceof ApiError ? err.message : "取得に失敗しました"));
  }, [id]);

  async function handleSpawn() {
    setError(null);
    setSpawning(true);
    try {
      // 既にアクティブなインスタンスがあれば、SpawnInstance はそれを
      // そのまま返す（冪等）。UI 側は起動済み/新規どちらも同じ扱いでよい。
      const raw = await apiFetch<ApiInstance>(`/api/challenges/${id}/instances`, {
        method: "POST",
      });
      const inst = toInstance(raw);
      setInstance(inst);
      rememberInstance(id, inst.id);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "インスタンスの起動に失敗しました");
    } finally {
      setSpawning(false);
    }
  }

  if (!challenge && !error) return <p>読み込み中...</p>;
  if (error && !challenge) return <p className="text-sm text-red-600 dark:text-red-400">{error}</p>;
  if (!challenge) return null;

  return (
    <div className="mx-auto max-w-2xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold">{challenge.title}</h1>
        <div className="mt-2 flex flex-wrap gap-2 text-sm text-black/60 dark:text-white/60">
          <span>{challenge.category}</span>
          <span>・</span>
          <span>{challenge.difficulty}</span>
          <span>・</span>
          <span>{challenge.type}</span>
        </div>
      </div>

      <p className="whitespace-pre-wrap">{challenge.description}</p>

      <div className="space-y-3 rounded-lg border border-black/10 p-4 dark:border-white/15">
        <div className="flex items-center justify-between">
          <h2 className="font-medium">インスタンス</h2>
          {instance && <InstanceStatusBadge phase={instance.phase} />}
        </div>

        <button
          onClick={handleSpawn}
          disabled={spawning}
          className="rounded bg-foreground px-4 py-2 text-sm text-background disabled:opacity-50"
        >
          {spawning ? "起動中..." : "インスタンス起動"}
        </button>

        {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

        {instance && <ConnectionInfo instance={instance} />}
      </div>
    </div>
  );
}
