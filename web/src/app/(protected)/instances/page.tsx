"use client";

import { useEffect, useState } from "react";
import { apiFetch, ApiError } from "@/lib/api-client";
import { toInstance, type ApiInstance, type Instance } from "@/lib/types";
import { listKnownInstances, forgetInstance } from "@/lib/instance-tracker";
import { InstanceStatusBadge } from "@/components/InstanceStatusBadge";
import { ConnectionInfo } from "@/components/ConnectionInfo";

// 「自分のinstance一覧」を返すAPIが無いため、このブラウザで起動した
// instance（localStorageに記録済みのID）だけを引き直す簡易版。
export default function InstancesPage() {
  const [instances, setInstances] = useState<Instance[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const [restartingId, setRestartingId] = useState<string | null>(null);
  const [destroyingId, setDestroyingId] = useState<string | null>(null);

  async function reload() {
    setLoading(true);
    setError(null);
    const known = listKnownInstances();
    const results: Instance[] = [];
    for (const k of known) {
      try {
        const raw = await apiFetch<ApiInstance>(`/api/instances/${k.instanceId}`);
        results.push(toInstance(raw));
      } catch (err) {
        // 403/404等で引けなくなったものはローカルの追跡対象から外す
        if (err instanceof ApiError && (err.status === 403 || err.status === 404)) {
          forgetInstance(k.instanceId);
        }
      }
    }
    setInstances((prev) => {
      const prevById = new Map(prev.map((inst) => [inst.id, inst]));
      return results.map((inst) => {
        const existing = prevById.get(inst.id);
        if (!existing) return inst;
        return {
          ...inst,
          sshUsername: inst.sshUsername ?? existing.sshUsername,
          sshPassword: inst.sshPassword ?? existing.sshPassword,
        };
      });
    });
    setLoading(false);
  }

  useEffect(() => {
    // マウント時にlocalStorageのキャッシュを引き直して一覧を取得する、
    // 意図した初回fetch。
    // eslint-disable-next-line react-hooks/set-state-in-effect
    reload();
  }, []);

  async function handleRestart(instanceId: string) {
    setError(null);
    setMessage(null);
    setRestartingId(instanceId);
    try {
      await apiFetch(`/api/instances/${instanceId}/restart`, { method: "POST" });
      setMessage("インスタンスを再起動しました。");
      await reload();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "再起動に失敗しました");
    } finally {
      setRestartingId(null);
    }
  }

  async function handleDestroy(instanceId: string) {
    setError(null);
    setMessage(null);
    setDestroyingId(instanceId);
    try {
      await apiFetch(`/api/instances/${instanceId}`, { method: "DELETE" });
      forgetInstance(instanceId);
      setMessage("インスタンスを破棄しました。");
      await reload();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "破棄に失敗しました");
    } finally {
      setDestroyingId(null);
    }
  }

  return (
    <div className="mx-auto max-w-2xl space-y-4">
      <div className="flex items-center justify-between gap-4">
        <h1 className="text-2xl font-semibold">My Instances</h1>
        <button
          onClick={reload}
          disabled={loading}
          className="rounded border border-black/15 px-3 py-1.5 text-sm hover:bg-black/5 disabled:opacity-50 dark:border-white/20 dark:hover:bg-white/10"
        >
          {loading ? "更新中..." : "状態を更新"}
        </button>
      </div>
      <p className="text-sm text-black/60 dark:text-white/60">
        このブラウザで起動したインスタンスのみ表示されます。SSH パスワードはコンテナ起動後に初めて取得したタイミングで一度だけ表示されます。まだ表示されない場合は「状態を更新」を押してください。
      </p>

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
      {message && <p className="text-sm text-green-700 dark:text-green-400">{message}</p>}
      {loading && <p>読み込み中...</p>}
      {!loading && instances.length === 0 && <p>起動中のインスタンスはありません。</p>}

      <div className="space-y-4">
        {instances.map((instance) => {
          const isRestarting = restartingId === instance.id;
          const isDestroying = destroyingId === instance.id;
          const isInactive = instance.phase === "terminated" || instance.phase === "terminating";
          return (
            <div key={instance.id} className="space-y-3 rounded-lg border border-black/10 p-4 dark:border-white/15">
              <div className="flex items-center justify-between">
                <span className="text-sm text-black/60 dark:text-white/60">{instance.id}</span>
                <InstanceStatusBadge phase={instance.phase} />
              </div>
              <ConnectionInfo instance={instance} />
              <div className="flex items-center gap-2">
                <button
                  onClick={() => handleRestart(instance.id)}
                  disabled={isRestarting || isDestroying || isInactive}
                  className="rounded border border-black/15 px-3 py-1.5 text-sm hover:bg-black/5 disabled:opacity-50 dark:border-white/20 dark:hover:bg-white/10"
                >
                  {isRestarting ? "再起動中..." : "再起動"}
                </button>
                <button
                  onClick={() => handleDestroy(instance.id)}
                  disabled={isRestarting || isDestroying}
                  className="rounded border border-red-300 px-3 py-1.5 text-sm text-red-700 hover:bg-red-50 disabled:opacity-50 dark:border-red-800 dark:text-red-400 dark:hover:bg-red-950/40"
                >
                  {isDestroying ? "破棄中..." : "破棄"}
                </button>
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}
