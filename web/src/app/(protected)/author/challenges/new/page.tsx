"use client";

import { useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import { apiFetch, ApiError } from "@/lib/api-client";
import {
  CHALLENGE_TYPES,
  DIFFICULTIES,
  RUNTIME_CLASSES,
  type ApiChallenge,
  type CreateChallengeRequest,
  type RuntimeClass,
} from "@/lib/types";

export default function NewChallengePage() {
  const router = useRouter();
  const [form, setForm] = useState<CreateChallengeRequest>({
    title: "",
    description: "",
    category: "",
    difficulty: "easy",
    type: "web_shared",
    runtime_class: "",
  });
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setSubmitting(true);
    try {
      const created = await apiFetch<ApiChallenge>("/api/challenges", {
        method: "POST",
        body: form,
      });
      router.push(`/author/challenges/${created.id}`);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "作成に失敗しました");
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="mx-auto max-w-lg space-y-6">
      <h1 className="text-2xl font-semibold">新規Challenge作成</h1>

      <form onSubmit={handleSubmit} className="space-y-4">
        <div className="space-y-1">
          <label className="text-sm font-medium">タイトル</label>
          <input
            required
            value={form.title}
            onChange={(e) => setForm({ ...form, title: e.target.value })}
            className="w-full rounded border border-black/15 px-3 py-2 dark:border-white/20 dark:bg-black"
          />
        </div>

        <div className="space-y-1">
          <label className="text-sm font-medium">説明</label>
          <textarea
            value={form.description}
            onChange={(e) => setForm({ ...form, description: e.target.value })}
            rows={4}
            className="w-full rounded border border-black/15 px-3 py-2 dark:border-white/20 dark:bg-black"
          />
        </div>

        <div className="space-y-1">
          <label className="text-sm font-medium">カテゴリ</label>
          <input
            required
            value={form.category}
            onChange={(e) => setForm({ ...form, category: e.target.value })}
            className="w-full rounded border border-black/15 px-3 py-2 dark:border-white/20 dark:bg-black"
          />
        </div>

        <div className="grid grid-cols-2 gap-4">
          <div className="space-y-1">
            <label className="text-sm font-medium">難易度</label>
            <select
              value={form.difficulty}
              onChange={(e) => setForm({ ...form, difficulty: e.target.value })}
              className="w-full rounded border border-black/15 px-3 py-2 dark:border-white/20 dark:bg-black"
            >
              {DIFFICULTIES.map((d) => (
                <option key={d} value={d}>
                  {d}
                </option>
              ))}
            </select>
          </div>

          <div className="space-y-1">
            <label className="text-sm font-medium">タイプ</label>
            <select
              value={form.type}
              onChange={(e) => setForm({ ...form, type: e.target.value })}
              className="w-full rounded border border-black/15 px-3 py-2 dark:border-white/20 dark:bg-black"
            >
              {CHALLENGE_TYPES.map((t) => (
                <option key={t} value={t}>
                  {t}
                </option>
              ))}
            </select>
          </div>
        </div>

        <div className="space-y-1">
          <label className="text-sm font-medium">RuntimeClass</label>
          <select
            value={form.runtime_class ?? ""}
            onChange={(e) => setForm({ ...form, runtime_class: e.target.value as RuntimeClass })}
            className="w-full rounded border border-black/15 px-3 py-2 dark:border-white/20 dark:bg-black"
          >
            {RUNTIME_CLASSES.map((rc) => (
              <option key={rc || "default"} value={rc}>
                {rc === "" ? "既定（クラスタデフォルト）" : rc}
              </option>
            ))}
          </select>
        </div>

        {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

        <button
          type="submit"
          disabled={submitting}
          className="w-full rounded bg-foreground px-4 py-2 text-background disabled:opacity-50"
        >
          {submitting ? "作成中..." : "作成"}
        </button>
      </form>
    </div>
  );
}
