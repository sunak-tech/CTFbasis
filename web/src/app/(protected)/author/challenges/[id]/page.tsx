"use client";

import { use, useEffect, useState, type FormEvent } from "react";
import { apiFetch, ApiError } from "@/lib/api-client";
import { toChallenge, type ApiChallenge, type Challenge, type UpdateChallengeRequest } from "@/lib/types";

export default function EditChallengePage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = use(params);

  const [challenge, setChallenge] = useState<Challenge | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);

  const [updateForm, setUpdateForm] = useState<UpdateChallengeRequest>({});
  const [updateError, setUpdateError] = useState<string | null>(null);
  const [updating, setUpdating] = useState(false);

  const [file, setFile] = useState<File | null>(null);
  const [internalPort, setInternalPort] = useState("");
  const [uploadError, setUploadError] = useState<string | null>(null);
  const [uploading, setUploading] = useState(false);

  const [publishError, setPublishError] = useState<string | null>(null);
  const [publishing, setPublishing] = useState(false);

  async function load() {
    try {
      const raw = await apiFetch<ApiChallenge>(`/api/challenges/${id}`);
      const c = toChallenge(raw);
      setChallenge(c);
      setUpdateForm({
        title: c.title,
        resource_cpu: c.resourceCpu,
        resource_memory: c.resourceMemory,
        ttl_seconds: c.ttlSeconds,
      });
    } catch (err) {
      setLoadError(err instanceof ApiError ? err.message : "取得に失敗しました");
    }
  }

  useEffect(() => {
    // idが変わるたびにchallenge詳細を取り直す、意図した初回/再fetch。
    // eslint-disable-next-line react-hooks/set-state-in-effect
    load();
  }, [id]);

  async function handleUpdate(e: FormEvent) {
    e.preventDefault();
    setUpdateError(null);
    setUpdating(true);
    try {
      const raw = await apiFetch<ApiChallenge>(`/api/challenges/${id}`, {
        method: "PATCH",
        body: updateForm,
      });
      setChallenge(toChallenge(raw));
    } catch (err) {
      setUpdateError(err instanceof ApiError ? err.message : "更新に失敗しました");
    } finally {
      setUpdating(false);
    }
  }

  async function handleUpload(e: FormEvent) {
    e.preventDefault();
    setUploadError(null);
    if (!file) {
      setUploadError("ファイルを選択してください");
      return;
    }
    setUploading(true);
    try {
      const formData = new FormData();
      formData.append("file", file);
      formData.append("internal_port", internalPort);
      const raw = await apiFetch<ApiChallenge>(`/api/challenges/${id}/artifact`, {
        method: "POST",
        rawBody: formData,
      });
      setChallenge(toChallenge(raw));
    } catch (err) {
      setUploadError(err instanceof ApiError ? err.message : "アップロードに失敗しました");
    } finally {
      setUploading(false);
    }
  }

  async function handlePublish() {
    setPublishError(null);
    setPublishing(true);
    try {
      const raw = await apiFetch<ApiChallenge>(`/api/challenges/${id}/publish`, {
        method: "POST",
      });
      setChallenge(toChallenge(raw));
    } catch (err) {
      // 403(所有者でない) / 400(image未設定) は respondServiceError
      // (api/internal/handler/helper.go) が message を返すのでそのまま表示する。
      setPublishError(err instanceof ApiError ? err.message : "公開に失敗しました");
    } finally {
      setPublishing(false);
    }
  }

  if (!challenge && !loadError) return <p>読み込み中...</p>;
  if (loadError && !challenge) {
    return <p className="text-sm text-red-600 dark:text-red-400">{loadError}</p>;
  }
  if (!challenge) return null;

  return (
    <div className="mx-auto max-w-2xl space-y-8">
      <div>
        <h1 className="text-2xl font-semibold">{challenge.title}</h1>
        <p className="mt-1 text-sm text-black/60 dark:text-white/60">
          {challenge.published ? "公開中" : "下書き"} ・ {challenge.type} ・ id: {challenge.id}
        </p>
      </div>

      <section className="space-y-3 rounded-lg border border-black/10 p-4 dark:border-white/15">
        <h2 className="font-medium">設定更新</h2>
        <form onSubmit={handleUpdate} className="space-y-3">
          <div className="space-y-1">
            <label className="text-sm font-medium">タイトル</label>
            <input
              value={updateForm.title ?? ""}
              onChange={(e) => setUpdateForm({ ...updateForm, title: e.target.value })}
              className="w-full rounded border border-black/15 px-3 py-2 text-sm dark:border-white/20 dark:bg-black"
            />
          </div>
          <div className="grid grid-cols-3 gap-3">
            <div className="space-y-1">
              <label className="text-sm font-medium">CPU</label>
              <input
                value={updateForm.resource_cpu ?? ""}
                onChange={(e) => setUpdateForm({ ...updateForm, resource_cpu: e.target.value })}
                className="w-full rounded border border-black/15 px-3 py-2 text-sm dark:border-white/20 dark:bg-black"
              />
            </div>
            <div className="space-y-1">
              <label className="text-sm font-medium">Memory</label>
              <input
                value={updateForm.resource_memory ?? ""}
                onChange={(e) => setUpdateForm({ ...updateForm, resource_memory: e.target.value })}
                className="w-full rounded border border-black/15 px-3 py-2 text-sm dark:border-white/20 dark:bg-black"
              />
            </div>
            <div className="space-y-1">
              <label className="text-sm font-medium">TTL(秒)</label>
              <input
                type="number"
                value={updateForm.ttl_seconds ?? 0}
                onChange={(e) =>
                  setUpdateForm({ ...updateForm, ttl_seconds: Number(e.target.value) })
                }
                className="w-full rounded border border-black/15 px-3 py-2 text-sm dark:border-white/20 dark:bg-black"
              />
            </div>
          </div>
          {updateError && <p className="text-sm text-red-600 dark:text-red-400">{updateError}</p>}
          <button
            type="submit"
            disabled={updating}
            className="rounded bg-foreground px-4 py-2 text-sm text-background disabled:opacity-50"
          >
            {updating ? "更新中..." : "更新"}
          </button>
        </form>
      </section>

      <section className="space-y-3 rounded-lg border border-black/10 p-4 dark:border-white/15">
        <h2 className="font-medium">Artifact アップロード</h2>
        <form onSubmit={handleUpload} className="space-y-3">
          <div className="space-y-1">
            <label className="text-sm font-medium">イメージ (docker save の tar)</label>
            <input
              type="file"
              accept=".tar"
              onChange={(e) => setFile(e.target.files?.[0] ?? null)}
              className="w-full text-sm"
            />
          </div>
          <div className="space-y-1">
            <label className="text-sm font-medium">internal_port</label>
            <input
              type="number"
              required
              value={internalPort}
              onChange={(e) => setInternalPort(e.target.value)}
              className="w-full rounded border border-black/15 px-3 py-2 text-sm dark:border-white/20 dark:bg-black"
            />
          </div>
          {challenge.image && (
            <p className="text-sm text-black/60 dark:text-white/60">
              現在のイメージ: <code>{challenge.image}</code>
            </p>
          )}
          {uploadError && <p className="text-sm text-red-600 dark:text-red-400">{uploadError}</p>}
          <button
            type="submit"
            disabled={uploading}
            className="rounded bg-foreground px-4 py-2 text-sm text-background disabled:opacity-50"
          >
            {uploading ? "アップロード中..." : "アップロード"}
          </button>
        </form>
      </section>

      <section className="space-y-3 rounded-lg border border-black/10 p-4 dark:border-white/15">
        <h2 className="font-medium">公開</h2>
        {challenge.published ? (
          <p className="text-sm text-green-700 dark:text-green-400">このchallengeは公開済みです。</p>
        ) : (
          <button
            onClick={handlePublish}
            disabled={publishing}
            className="rounded bg-foreground px-4 py-2 text-sm text-background disabled:opacity-50"
          >
            {publishing ? "公開中..." : "公開する"}
          </button>
        )}
        {publishError && <p className="text-sm text-red-600 dark:text-red-400">{publishError}</p>}
      </section>
    </div>
  );
}
