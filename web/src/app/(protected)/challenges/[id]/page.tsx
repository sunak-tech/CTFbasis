"use client";

import { use, useEffect, useState } from "react";
import { apiFetch, ApiError } from "@/lib/api-client";
import { toChallenge, toInstance, type ApiChallenge, type ApiInstance, type Challenge, type Instance } from "@/lib/types";
import { ConnectionInfo } from "@/components/ConnectionInfo";
import { InstanceStatusBadge } from "@/components/InstanceStatusBadge";
import { rememberInstance } from "@/lib/instance-tracker";

const SSH_POLL_INTERVAL_MS = 2000;
const SSH_POLL_MAX_ATTEMPTS = 15;

function mergeInstanceCredentials(prev: Instance | null, next: Instance): Instance {
  if (prev && prev.id === next.id) {
    return {
      ...next,
      sshUsername: next.sshUsername ?? prev.sshUsername,
      sshPassword: next.sshPassword ?? prev.sshPassword,
    };
  }
  return next;
}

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
  const [polling, setPolling] = useState(false);
  const [pollTimedOut, setPollTimedOut] = useState(false);
  const [refreshing, setRefreshing] = useState(false);

  useEffect(() => {
    apiFetch<ApiChallenge>(`/api/challenges/${id}`)
      .then((raw) => setChallenge(toChallenge(raw)))
      .catch((err) => setError(err instanceof ApiError ? err.message : "取得に失敗しました"));
  }, [id]);

  const instanceId = instance?.id;

  useEffect(() => {
    if (!polling || !instanceId) return;

    let cancelled = false;
    let timerId: ReturnType<typeof setTimeout> | null = null;
    let attempts = 0;

    async function pollCredentials() {
      if (cancelled) return;
      attempts += 1;
      try {
        const raw = await apiFetch<ApiInstance>(`/api/instances/${instanceId}`);
        if (cancelled) return;
        const updated = toInstance(raw);
        setInstance((prev) => mergeInstanceCredentials(prev, updated));
        if (
          updated.sshPassword ||
          updated.phase === "terminated" ||
          updated.phase === "terminating"
        ) {
          setPolling(false);
          return;
        }
      } catch {
        // コンテナ起動中の一時エラーは最大試行回数までリトライする
      }

      if (cancelled) return;
      if (attempts >= SSH_POLL_MAX_ATTEMPTS) {
        setPolling(false);
        setPollTimedOut(true);
        return;
      }

      timerId = setTimeout(pollCredentials, SSH_POLL_INTERVAL_MS);
    }

    timerId = setTimeout(pollCredentials, SSH_POLL_INTERVAL_MS);

    return () => {
      cancelled = true;
      if (timerId !== null) {
        clearTimeout(timerId);
      }
    };
  }, [polling, instanceId]);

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
      const alreadyHasPassword =
        instance?.id === inst.id && Boolean(instance.sshPassword);
      setInstance((prev) => mergeInstanceCredentials(prev, inst));
      rememberInstance(id, inst.id);

      const needsSshCredentials =
        challenge &&
        (challenge.type === "ssh" || challenge.type === "boot2root") &&
        !inst.sshPassword &&
        !alreadyHasPassword;
      if (needsSshCredentials) {
        setPollTimedOut(false);
        setPolling(true);
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "インスタンスの起動に失敗しました");
    } finally {
      setSpawning(false);
    }
  }

  async function handleRefreshConnection() {
    if (!instance) return;
    setError(null);
    setRefreshing(true);
    try {
      const raw = await apiFetch<ApiInstance>(`/api/instances/${instance.id}`);
      const updated = toInstance(raw);
      setInstance((prev) => mergeInstanceCredentials(prev, updated));
      if (updated.sshPassword) {
        setPolling(false);
        setPollTimedOut(false);
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "接続情報の再取得に失敗しました");
    } finally {
      setRefreshing(false);
    }
  }

  if (!challenge && !error) return <p>読み込み中...</p>;
  if (error && !challenge) return <p className="text-sm text-red-600 dark:text-red-400">{error}</p>;
  if (!challenge) return null;

  const isWebShared = challenge.type === "web_shared";
  const isSshChallenge = challenge.type === "ssh" || challenge.type === "boot2root";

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

      {isWebShared ? (
        <div className="space-y-3 rounded-lg border border-black/10 p-4 dark:border-white/15">
          <h2 className="font-medium">接続情報（共有チャレンジ）</h2>
          {challenge.sharedUrl ? (
            <div className="space-y-1">
              <p className="text-sm text-black/60 dark:text-white/60">
                この問題は共有インスタンスで稼働しています。以下のURLから直接アクセスしてください。
              </p>
              <a
                href={challenge.sharedUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-block break-all text-blue-600 underline dark:text-blue-400"
              >
                {challenge.sharedUrl}
              </a>
            </div>
          ) : (
            <p className="text-sm text-black/60 dark:text-white/60">
              共有URLはまだ利用できません。問題が未公開か、準備中の可能性があります。
            </p>
          )}
        </div>
      ) : (
        <div className="space-y-3 rounded-lg border border-black/10 p-4 dark:border-white/15">
          <div className="flex items-center justify-between">
            <h2 className="font-medium">インスタンス</h2>
            {instance && <InstanceStatusBadge phase={instance.phase} />}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              onClick={handleSpawn}
              disabled={spawning}
              className="rounded bg-foreground px-4 py-2 text-sm text-background disabled:opacity-50"
            >
              {spawning ? "起動中..." : "インスタンス起動"}
            </button>

            {isSshChallenge && instance && (
              <button
                onClick={handleRefreshConnection}
                disabled={refreshing || spawning}
                className="rounded border border-black/15 px-4 py-2 text-sm hover:bg-black/5 disabled:opacity-50 dark:border-white/20 dark:hover:bg-white/10"
              >
                {refreshing ? "再取得中..." : "接続情報を再取得"}
              </button>
            )}
          </div>

          {polling && (
            <p className="text-sm text-black/60 dark:text-white/60">
              SSH 認証情報を取得中...
            </p>
          )}

          {pollTimedOut && !polling && !instance?.sshPassword && (
            <p className="text-sm text-amber-700 dark:text-amber-400">
              SSH 認証情報の取得に時間がかかっています。しばらく待ってから「接続情報を再取得」を押してください。
            </p>
          )}

          {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

          {instance && <ConnectionInfo instance={instance} />}
        </div>
      )}
    </div>
  );
}
