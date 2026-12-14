"use client";

import { use, useEffect, useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import { apiFetch, ApiError } from "@/lib/api-client";
import {
  copyToClipboard,
  ctfdDeepLinkMarkdown,
  ctfdDeepLinkPath,
} from "@/lib/clipboard";
import {
  RUNTIME_CLASSES,
  toChallenge,
  type ApiChallenge,
  type Challenge,
  type UpdateChallengeRequest,
} from "@/lib/types";

export default function EditChallengePage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = use(params);
  const router = useRouter();

  const [challenge, setChallenge] = useState<Challenge | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);

  const [updateForm, setUpdateForm] = useState<UpdateChallengeRequest>({});
  const [updateError, setUpdateError] = useState<string | null>(null);
  const [updating, setUpdating] = useState(false);

  const [file, setFile] = useState<File | null>(null);
  const [internalPort, setInternalPort] = useState("");
  const [uploadError, setUploadError] = useState<string | null>(null);
  const [uploadSuccess, setUploadSuccess] = useState<string | null>(null);
  const [uploading, setUploading] = useState(false);

  const [publishError, setPublishError] = useState<string | null>(null);
  const [publishing, setPublishing] = useState(false);

  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);

  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  async function handleCopy(key: string, value: string) {
    const ok = await copyToClipboard(value);
    if (!ok) return;
    setCopiedKey(key);
    window.setTimeout(() => {
      setCopiedKey((prev) => (prev === key ? null : prev));
    }, 2000);
  }

  async function load() {
    try {
      const raw = await apiFetch<ApiChallenge>(`/api/challenges/${id}`);
      const c = toChallenge(raw);
      setChallenge(c);
      setInternalPort(c.internalPort ? String(c.internalPort) : "");
      setUpdateForm({
        title: c.title,
        resource_cpu: c.resourceCpu,
        resource_memory: c.resourceMemory,
        ttl_seconds: c.ttlSeconds,
        runtime_class: c.runtimeClass,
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
    setUploadSuccess(null);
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
      const uploaded = toChallenge(raw);
      setChallenge(uploaded);
      setInternalPort(uploaded.internalPort ? String(uploaded.internalPort) : internalPort);
      setUploadSuccess(
        uploaded.published && uploaded.type === "web_shared"
          ? "アップロードが完了し、公開中の web_shared Pod / Service を自動更新しました。"
          : "アップロードが完了しました。",
      );
    } catch (err) {
      if (err instanceof ApiError && err.status === 413) {
        setUploadError("アップロードサイズが上限を超えています（最大 512MB）");
      } else {
        setUploadError(err instanceof ApiError ? err.message : "アップロードに失敗しました");
      }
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
      await load();
    } catch (err) {
      // 403(所有者でない) / 400(image未設定) は respondServiceError
      // (api/internal/handler/helper.go) が message を返すのでそのまま表示する。
      setPublishError(err instanceof ApiError ? err.message : "公開に失敗しました");
    } finally {
      setPublishing(false);
    }
  }

  async function handleUnpublish() {
    setPublishError(null);
    setPublishing(true);
    try {
      const raw = await apiFetch<ApiChallenge>(`/api/challenges/${id}/unpublish`, {
        method: "POST",
      });
      setChallenge(toChallenge(raw));
    } catch (err) {
      setPublishError(err instanceof ApiError ? err.message : "非公開化に失敗しました");
    } finally {
      setPublishing(false);
    }
  }

  async function handleDelete() {
    if (!window.confirm("本当にこのchallengeを削除しますか？関連するinstanceも全て破棄されます。")) {
      return;
    }
    setDeleteError(null);
    setDeleting(true);
    try {
      await apiFetch(`/api/challenges/${id}`, { method: "DELETE" });
      router.push("/author/challenges");
    } catch (err) {
      setDeleteError(err instanceof ApiError ? err.message : "削除に失敗しました");
      setDeleting(false);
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
          <div className="space-y-1">
            <label className="text-sm font-medium">RuntimeClass</label>
            <select
              value={updateForm.runtime_class ?? ""}
              onChange={(e) => setUpdateForm({ ...updateForm, runtime_class: e.target.value })}
              className="w-full rounded border border-black/15 px-3 py-2 text-sm dark:border-white/20 dark:bg-black"
            >
              {RUNTIME_CLASSES.map((rc) => (
                <option key={rc || "default"} value={rc}>
                  {rc === "" ? "既定（クラスタデフォルト）" : rc}
                </option>
              ))}
            </select>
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
              className="block w-full text-sm text-black/80 file:mr-4 file:rounded file:border-0 file:bg-foreground file:px-3 file:py-1.5 file:text-sm file:font-medium file:text-background hover:file:opacity-90 dark:text-white/80"
            />
          </div>
          <div className="space-y-1">
            <label className="text-sm font-medium">コンテナ内待受ポート (internal_port)</label>
            <input
              type="number"
              min={1}
              max={65535}
              required
              placeholder="例: 80 / 9999 / 22"
              value={internalPort}
              onChange={(e) => setInternalPort(e.target.value)}
              className="w-full rounded border border-black/15 px-3 py-2 text-sm dark:border-white/20 dark:bg-black"
            />
            <p className="text-xs text-black/60 dark:text-white/60">
              コンテナ内でアプリが待ち受けるポート番号（例: 非root Web=8080/3000, pwn=9999, ssh=22）。実際の待受ポートと不一致だと 502/503 や接続拒否になります。web_shared / web_private の公開 URL のポート自体は変わらず、裏側のコンテナ転送先ポートのみ変更されます。
            </p>
          </div>
          {challenge.image && (
            <p className="text-sm text-black/60 dark:text-white/60">
              現在のイメージ: <code>{challenge.image}</code>
              {challenge.internalPort ? (
                <>
                  {" "}
                  / 待受ポート: <code>{challenge.internalPort}</code>
                </>
              ) : null}
            </p>
          )}
          {uploadSuccess && <p className="text-sm text-green-700 dark:text-green-400">{uploadSuccess}</p>}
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
          <div className="space-y-2">
            <p className="text-sm text-green-700 dark:text-green-400">このchallengeは公開済みです。</p>
            <button
              onClick={handleUnpublish}
              disabled={publishing}
              className="rounded border border-black/15 px-4 py-2 text-sm disabled:opacity-50 dark:border-white/20"
            >
              {publishing ? "処理中..." : "非公開に戻す"}
            </button>
          </div>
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

      <section className="space-y-3 rounded-lg border border-black/10 p-4 dark:border-white/15">
        <h2 className="font-medium">CTFd 連携リンク</h2>
        <p className="text-xs text-black/60 dark:text-white/60">
          CTFd の問題説明（Markdown）にそのまま貼り付けて使えます。<code>ctfbasis_sso</code> プラグインにより自動で別タブで開きます。
        </p>
        {!challenge.published && (
          <p className="rounded border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-300">
            現在は下書き状態です。CTFd に貼ったリンクから参加者が開くには、先に上の「公開する」を実行してください。
          </p>
        )}
        <div className="space-y-2">
          <div className="space-y-1">
            <p className="text-xs font-medium text-black/70 dark:text-white/70">CTFd Markdown 用</p>
            <div className="flex items-center gap-2">
              <code className="flex-1 overflow-x-auto rounded bg-black/5 px-2.5 py-1.5 text-xs dark:bg-white/10">
                {ctfdDeepLinkMarkdown(challenge.id)}
              </code>
              <button
                type="button"
                onClick={() => handleCopy("markdown", ctfdDeepLinkMarkdown(challenge.id))}
                className="shrink-0 rounded border border-black/15 px-3 py-1.5 text-xs hover:bg-black/5 dark:border-white/20 dark:hover:bg-white/10"
              >
                {copiedKey === "markdown" ? "コピー済み" : "コピー"}
              </button>
            </div>
          </div>

          <div className="space-y-1">
            <p className="text-xs font-medium text-black/70 dark:text-white/70">パスのみ</p>
            <div className="flex items-center gap-2">
              <code className="flex-1 overflow-x-auto rounded bg-black/5 px-2.5 py-1.5 text-xs dark:bg-white/10">
                {ctfdDeepLinkPath(challenge.id)}
              </code>
              <button
                type="button"
                onClick={() => handleCopy("path", ctfdDeepLinkPath(challenge.id))}
                className="shrink-0 rounded border border-black/15 px-3 py-1.5 text-xs hover:bg-black/5 dark:border-white/20 dark:hover:bg-white/10"
              >
                {copiedKey === "path" ? "コピー済み" : "コピー"}
              </button>
            </div>
          </div>

          {challenge.type === "web_shared" && challenge.published && challenge.sharedUrl && (
            <div className="space-y-1">
              <p className="text-xs font-medium text-black/70 dark:text-white/70">
                共有問題 URL（直接リンク / web_shared のみ）
              </p>
              <div className="flex items-center gap-2">
                <code className="flex-1 overflow-x-auto rounded bg-black/5 px-2.5 py-1.5 text-xs dark:bg-white/10">
                  {challenge.sharedUrl}
                </code>
                <button
                  type="button"
                  onClick={() => handleCopy("sharedUrl", challenge.sharedUrl!)}
                  className="shrink-0 rounded border border-black/15 px-3 py-1.5 text-xs hover:bg-black/5 dark:border-white/20 dark:hover:bg-white/10"
                >
                  {copiedKey === "sharedUrl" ? "コピー済み" : "コピー"}
                </button>
              </div>
            </div>
          )}
        </div>
      </section>

      <section className="space-y-3 rounded-lg border border-red-300 p-4 dark:border-red-800">
        <h2 className="font-medium text-red-700 dark:text-red-400">削除</h2>
        <p className="text-sm text-black/60 dark:text-white/60">
          このchallengeを削除します。関連するinstanceも全て破棄されます。この操作は取り消せません。
        </p>
        <button
          onClick={handleDelete}
          disabled={deleting}
          className="rounded border border-red-400 px-4 py-2 text-sm text-red-700 hover:bg-red-50 disabled:opacity-50 dark:border-red-700 dark:text-red-400 dark:hover:bg-red-950/40"
        >
          {deleting ? "削除中..." : "このchallengeを削除する"}
        </button>
        {deleteError && <p className="text-sm text-red-600 dark:text-red-400">{deleteError}</p>}
      </section>
    </div>
  );
}
