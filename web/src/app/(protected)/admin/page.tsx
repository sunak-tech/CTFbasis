"use client";

import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import Link from "next/link";
import { apiFetch, ApiError } from "@/lib/api-client";
import { InstanceStatusBadge } from "@/components/InstanceStatusBadge";
import { Pagination } from "@/components/Pagination";
import {
  toChallenge,
  toInstance,
  USER_ROLES,
  type AdminCleanupResponse,
  type AdminStats,
  type AdminUser,
  type ApiChallenge,
  type ApiInstance,
  type Challenge,
  type Instance,
  type UserRole,
} from "@/lib/types";

const CREATE_USER_ROLES: readonly UserRole[] = ["author", "admin", "player"];
const PAGE_SIZE = 30;

type InstanceStatusFilter = "active" | "terminated" | "all";

function clampPage(page: number, totalItems: number, pageSize: number): number {
  const totalPages = Math.max(1, Math.ceil(totalItems / pageSize));
  return Math.min(Math.max(1, page), totalPages);
}

function formatDateTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString("ja-JP");
}

function formatConnection(inst: Instance): string {
  if (inst.connUrl) return inst.connUrl;
  if (inst.connHost && inst.connPort) {
    return `${inst.connHost}:${inst.connPort}`;
  }
  return "-";
}

export default function AdminDashboardPage() {
  const [stats, setStats] = useState<AdminStats | null>(null);
  const [challenges, setChallenges] = useState<Challenge[]>([]);
  const [instances, setInstances] = useState<Instance[]>([]);
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [roleDrafts, setRoleDrafts] = useState<Record<string, UserRole>>({});

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [cleaning, setCleaning] = useState(false);
  const [cleanupMessage, setCleanupMessage] = useState<string | null>(null);

  const [updatingUserId, setUpdatingUserId] = useState<string | null>(null);
  const [roleMessage, setRoleMessage] = useState<string | null>(null);

  const [destroyingInstanceId, setDestroyingInstanceId] = useState<string | null>(null);
  const [instanceMessage, setInstanceMessage] = useState<string | null>(null);

  const [newUsername, setNewUsername] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [newRole, setNewRole] = useState<UserRole>("author");
  const [creatingUser, setCreatingUser] = useState(false);
  const [createUserError, setCreateUserError] = useState<string | null>(null);
  const [createUserMessage, setCreateUserMessage] = useState<string | null>(null);

  const [challengesPage, setChallengesPage] = useState(1);
  const [instancesPage, setInstancesPage] = useState(1);
  const [usersPage, setUsersPage] = useState(1);
  const [instanceFilter, setInstanceFilter] = useState<InstanceStatusFilter>("active");

  const fetchAll = useCallback(async () => {
    const [statsRes, instancesRes, usersRes, challengesRes] = await Promise.all([
      apiFetch<AdminStats>("/api/admin/stats"),
      apiFetch<ApiInstance[]>("/api/admin/instances"),
      apiFetch<AdminUser[]>("/api/admin/users"),
      apiFetch<ApiChallenge[]>("/api/author/challenges"),
    ]);
    return { statsRes, instancesRes, usersRes, challengesRes };
  }, []);

  const applyAdminData = useCallback(
    (data: {
      statsRes: AdminStats;
      instancesRes: ApiInstance[];
      usersRes: AdminUser[];
      challengesRes: ApiChallenge[];
    }) => {
      setStats(data.statsRes);
      setInstances(data.instancesRes.map(toInstance));
      setUsers(data.usersRes);
      setRoleDrafts(
        Object.fromEntries(data.usersRes.map((u) => [u.id, u.role])) as Record<string, UserRole>,
      );
      setChallenges(data.challengesRes.map(toChallenge));
    },
    [],
  );

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const data = await fetchAll();
      applyAdminData(data);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "管理データの取得に失敗しました");
    } finally {
      setLoading(false);
    }
  }, [applyAdminData, fetchAll]);

  useEffect(() => {
    let cancelled = false;
    fetchAll()
      .then((data) => {
        if (!cancelled) {
          applyAdminData(data);
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setError(err instanceof ApiError ? err.message : "管理データの取得に失敗しました");
        }
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [applyAdminData, fetchAll]);

  const challengeTitleById = useMemo(
    () => new Map(challenges.map((c) => [c.id, c.title])),
    [challenges],
  );
  const usernameById = useMemo(
    () => new Map(users.map((u) => [u.id, u.username])),
    [users],
  );

  const activeInstances = useMemo(
    () => instances.filter((inst) => inst.phase !== "terminated"),
    [instances],
  );
  const terminatedInstances = useMemo(
    () => instances.filter((inst) => inst.phase === "terminated"),
    [instances],
  );
  const filteredInstances = useMemo(() => {
    if (instanceFilter === "active") return activeInstances;
    if (instanceFilter === "terminated") return terminatedInstances;
    return instances;
  }, [activeInstances, instanceFilter, instances, terminatedInstances]);

  const safeChallengesPage = clampPage(challengesPage, challenges.length, PAGE_SIZE);
  const safeInstancesPage = clampPage(instancesPage, filteredInstances.length, PAGE_SIZE);
  const safeUsersPage = clampPage(usersPage, users.length, PAGE_SIZE);

  const paginatedChallenges = useMemo(
    () =>
      challenges.slice(
        (safeChallengesPage - 1) * PAGE_SIZE,
        safeChallengesPage * PAGE_SIZE,
      ),
    [challenges, safeChallengesPage],
  );
  const paginatedInstances = useMemo(
    () =>
      filteredInstances.slice(
        (safeInstancesPage - 1) * PAGE_SIZE,
        safeInstancesPage * PAGE_SIZE,
      ),
    [filteredInstances, safeInstancesPage],
  );
  const paginatedUsers = useMemo(
    () => users.slice((safeUsersPage - 1) * PAGE_SIZE, safeUsersPage * PAGE_SIZE),
    [users, safeUsersPage],
  );

  function handleInstanceFilterChange(nextFilter: InstanceStatusFilter) {
    setInstanceFilter(nextFilter);
    setInstancesPage(1);
  }

  async function handleCleanup() {
    setCleaning(true);
    setCleanupMessage(null);
    setError(null);
    try {
      const res = await apiFetch<AdminCleanupResponse>("/api/admin/cleanup", {
        method: "POST",
      });
      const detail = res.errors ? ` (一部エラー: ${res.errors})` : "";
      setCleanupMessage(`期限切れインスタンスを ${res.destroyed} 件削除しました${detail}`);
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Cleanup に失敗しました");
    } finally {
      setCleaning(false);
    }
  }

  async function handleRoleChange(user: AdminUser) {
    const nextRole = roleDrafts[user.id];
    if (!nextRole || nextRole === user.role) return;
    setUpdatingUserId(user.id);
    setRoleMessage(null);
    setError(null);
    try {
      const updated = await apiFetch<AdminUser>(`/api/admin/users/${user.id}/role`, {
        method: "PATCH",
        body: { role: nextRole },
      });
      setUsers((prev) => prev.map((u) => (u.id === updated.id ? updated : u)));
      setRoleMessage(`${updated.username} のロールを ${updated.role} に変更しました`);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "ロール変更に失敗しました");
    } finally {
      setUpdatingUserId(null);
    }
  }

  async function handleCreateUser(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const trimmedUsername = newUsername.trim();
    if (!trimmedUsername) {
      setCreateUserError("ユーザー名を入力してください");
      return;
    }
    setCreatingUser(true);
    setCreateUserError(null);
    setCreateUserMessage(null);
    try {
      const created = await apiFetch<AdminUser>("/api/admin/users", {
        method: "POST",
        body: {
          username: trimmedUsername,
          password: newPassword,
          role: newRole,
        },
      });
      setNewUsername("");
      setNewPassword("");
      setNewRole("author");
      setCreateUserMessage(`ユーザー ${created.username} (${created.role}) を作成しました`);
      await load();
    } catch (err) {
      if (err instanceof ApiError) {
        setCreateUserError(err.message);
      } else {
        setCreateUserError("ユーザーの作成に失敗しました");
      }
    } finally {
      setCreatingUser(false);
    }
  }

  async function handleForceDestroy(inst: Instance) {
    const challengeName = challengeTitleById.get(inst.challengeId) ?? inst.challengeId;
    const username = usernameById.get(inst.userId) ?? inst.userId;
    if (
      !window.confirm(
        `インスタンス (${inst.id.slice(0, 8)}… / ${challengeName} / ${username}) を強制破棄しますか？`,
      )
    ) {
      return;
    }
    setDestroyingInstanceId(inst.id);
    setInstanceMessage(null);
    setError(null);
    try {
      await apiFetch(`/api/admin/instances/${inst.id}`, {
        method: "DELETE",
      });
      setInstanceMessage(`インスタンス ${inst.id.slice(0, 8)}… を強制破棄しました`);
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "強制破棄に失敗しました");
    } finally {
      setDestroyingInstanceId(null);
    }
  }

  return (
    <div className="mx-auto max-w-6xl space-y-8">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <h1 className="text-2xl font-semibold">Admin Dashboard</h1>
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={load}
            disabled={loading}
            className="rounded border border-black/15 px-3 py-2 text-sm disabled:opacity-50 dark:border-white/20"
          >
            {loading ? "更新中..." : "更新"}
          </button>
          <button
            type="button"
            onClick={handleCleanup}
            disabled={cleaning}
            className="rounded bg-foreground px-4 py-2 text-sm text-background disabled:opacity-50"
          >
            {cleaning ? "Cleanup 実行中..." : "期限切れを一括削除 (Cleanup)"}
          </button>
        </div>
      </div>

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
      {cleanupMessage && (
        <p className="text-sm text-green-700 dark:text-green-400">{cleanupMessage}</p>
      )}
      {roleMessage && (
        <p className="text-sm text-green-700 dark:text-green-400">{roleMessage}</p>
      )}
      {instanceMessage && (
        <p className="text-sm text-green-700 dark:text-green-400">{instanceMessage}</p>
      )}

      {/* 統計サマリー */}
      {stats && (
        <section className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <div className="rounded-lg border border-black/10 p-4 dark:border-white/15">
            <p className="text-xs text-black/60 dark:text-white/60">総ユーザー数</p>
            <p className="mt-1 text-2xl font-semibold">{stats.total_users}</p>
          </div>
          <div className="rounded-lg border border-black/10 p-4 dark:border-white/15">
            <p className="text-xs text-black/60 dark:text-white/60">公開問題 / 下書き</p>
            <p className="mt-1 text-2xl font-semibold">
              {stats.challenges_published}{" "}
              <span className="text-base font-normal text-black/60 dark:text-white/60">
                / {stats.challenges_draft}
              </span>
            </p>
          </div>
          <div className="rounded-lg border border-black/10 p-4 dark:border-white/15">
            <p className="text-xs text-black/60 dark:text-white/60">稼働インスタンス</p>
            <p className="mt-1 text-2xl font-semibold">{stats.running_instances}</p>
          </div>
          <div className="rounded-lg border border-black/10 p-4 dark:border-white/15">
            <p className="text-xs text-black/60 dark:text-white/60">タイプ別稼働数</p>
            <div className="mt-1 space-y-0.5 text-xs">
              {Object.keys(stats.instances_by_type).length === 0 ? (
                <p className="text-black/50 dark:text-white/50">なし</p>
              ) : (
                Object.entries(stats.instances_by_type).map(([type, count]) => (
                  <p key={type}>
                    <code>{type}</code>: {count}
                  </p>
                ))
              )}
            </div>
          </div>
        </section>
      )}

      {/* 全問題一覧 */}
      <section className="space-y-3">
        <div className="flex items-center justify-between">
          <h2 className="text-lg font-semibold">全問題一覧 ({challenges.length})</h2>
          <Link
            href="/author/challenges/new"
            className="rounded border border-black/15 px-3 py-1.5 text-xs hover:bg-black/5 dark:border-white/20 dark:hover:bg-white/10"
          >
            問題を作成
          </Link>
        </div>
        {challenges.length === 0 ? (
          <p className="text-sm text-black/60 dark:text-white/60">問題はまだありません。</p>
        ) : (
          <>
            <div className="overflow-x-auto rounded-lg border border-black/10 dark:border-white/15">
              <table className="w-full text-left text-sm">
                <thead className="border-b border-black/10 bg-black/[0.02] text-xs text-black/60 dark:border-white/15 dark:bg-white/[0.03] dark:text-white/60">
                  <tr>
                    <th className="px-3 py-2">タイトル</th>
                    <th className="px-3 py-2">状態</th>
                    <th className="px-3 py-2">タイプ</th>
                    <th className="px-3 py-2">カテゴリ / 難易度</th>
                    <th className="px-3 py-2">イメージ / ポート</th>
                    <th className="px-3 py-2">操作</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-black/10 dark:divide-white/10">
                  {paginatedChallenges.map((c) => (
                    <tr key={c.id}>
                      <td className="px-3 py-2 font-medium">{c.title}</td>
                      <td className="px-3 py-2">
                        <span
                          className={`rounded px-2 py-0.5 text-xs font-medium ${
                            c.published
                              ? "bg-green-100 text-green-800 dark:bg-green-900/40 dark:text-green-300"
                              : "bg-gray-100 text-gray-700 dark:bg-gray-800 dark:text-gray-300"
                          }`}
                        >
                          {c.published ? "公開中" : "下書き"}
                        </span>
                      </td>
                      <td className="px-3 py-2 font-mono text-xs">{c.type}</td>
                      <td className="px-3 py-2 text-xs text-black/70 dark:text-white/70">
                        {c.category} / {c.difficulty}
                      </td>
                      <td className="px-3 py-2 text-xs text-black/70 dark:text-white/70">
                        {c.image ? `設定済 (port: ${c.internalPort ?? "-"})` : "未設定"}
                      </td>
                      <td className="px-3 py-2">
                        <Link
                          href={`/author/challenges/${c.id}`}
                          className="text-xs text-blue-600 underline dark:text-blue-400"
                        >
                          編集
                        </Link>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <Pagination
              currentPage={safeChallengesPage}
              totalItems={challenges.length}
              pageSize={PAGE_SIZE}
              onPageChange={setChallengesPage}
              ariaLabel="問題一覧のページネーション"
            />
          </>
        )}
      </section>

      {/* 全インスタンス一覧 */}
      <section className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="text-lg font-semibold">全インスタンス一覧 ({instances.length})</h2>
          <div
            role="tablist"
            aria-label="インスタンス状態フィルタ"
            className="flex flex-wrap items-center gap-1.5"
          >
            {(
              [
                { key: "active", label: "稼働中", count: activeInstances.length },
                { key: "terminated", label: "終了済み", count: terminatedInstances.length },
                { key: "all", label: "すべて", count: instances.length },
              ] as const
            ).map((tab) => {
              const selected = instanceFilter === tab.key;
              return (
                <button
                  key={tab.key}
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  onClick={() => handleInstanceFilterChange(tab.key)}
                  className={
                    selected
                      ? "rounded border border-foreground bg-foreground px-3 py-1 text-xs font-medium text-background"
                      : "rounded border border-black/15 px-3 py-1 text-xs hover:bg-black/5 dark:border-white/20 dark:hover:bg-white/10"
                  }
                >
                  {tab.label} ({tab.count})
                </button>
              );
            })}
          </div>
        </div>
        {filteredInstances.length === 0 ? (
          <p className="text-sm text-black/60 dark:text-white/60">
            {instances.length === 0
              ? "インスタンスはありません。"
              : instanceFilter === "active"
                ? "稼働中のインスタンスはありません。"
                : instanceFilter === "terminated"
                  ? "終了済みのインスタンスはありません。"
                  : "インスタンスはありません。"}
          </p>
        ) : (
          <>
            <div className="overflow-x-auto rounded-lg border border-black/10 dark:border-white/15">
              <table className="w-full text-left text-sm">
                <thead className="border-b border-black/10 bg-black/[0.02] text-xs text-black/60 dark:border-white/15 dark:bg-white/[0.03] dark:text-white/60">
                  <tr>
                    <th className="px-3 py-2">状態</th>
                    <th className="px-3 py-2">問題</th>
                    <th className="px-3 py-2">ユーザー</th>
                    <th className="px-3 py-2">接続先</th>
                    <th className="px-3 py-2">有効期限</th>
                    <th className="px-3 py-2">Instance ID</th>
                    <th className="px-3 py-2">操作</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-black/10 dark:divide-white/10">
                  {paginatedInstances.map((inst) => {
                    const busy = destroyingInstanceId === inst.id;
                    return (
                      <tr key={inst.id}>
                        <td className="px-3 py-2">
                          <InstanceStatusBadge phase={inst.phase} />
                        </td>
                        <td className="px-3 py-2">
                          {challengeTitleById.get(inst.challengeId) ?? (
                            <span className="font-mono text-xs">{inst.challengeId}</span>
                          )}
                        </td>
                        <td className="px-3 py-2">
                          {usernameById.get(inst.userId) ?? (
                            <span className="font-mono text-xs">{inst.userId}</span>
                          )}
                        </td>
                        <td className="px-3 py-2 font-mono text-xs">{formatConnection(inst)}</td>
                        <td className="px-3 py-2 text-xs text-black/70 dark:text-white/70">
                          {formatDateTime(inst.expiresAt)}
                        </td>
                        <td className="px-3 py-2 font-mono text-xs text-black/60 dark:text-white/60">
                          {inst.id.slice(0, 8)}…
                        </td>
                        <td className="px-3 py-2">
                          {inst.phase !== "terminated" ? (
                            <button
                              type="button"
                              onClick={() => handleForceDestroy(inst)}
                              disabled={busy}
                              className="rounded border border-red-300 px-2.5 py-1 text-xs text-red-700 hover:bg-red-50 disabled:opacity-50 dark:border-red-800 dark:text-red-400 dark:hover:bg-red-950/40"
                            >
                              {busy ? "破棄中..." : "強制破棄"}
                            </button>
                          ) : (
                            <span className="text-xs text-black/40 dark:text-white/40">-</span>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
            <Pagination
              currentPage={safeInstancesPage}
              totalItems={filteredInstances.length}
              pageSize={PAGE_SIZE}
              onPageChange={setInstancesPage}
              ariaLabel="インスタンス一覧のページネーション"
            />
          </>
        )}
      </section>

      {/* 全ユーザー一覧 */}
      <section className="space-y-4">
        <h2 className="text-lg font-semibold">全ユーザー一覧 ({users.length})</h2>

        <form
          onSubmit={handleCreateUser}
          className="space-y-4 rounded-lg border border-black/10 p-4 dark:border-white/15"
        >
          <h3 className="text-sm font-semibold">スタッフアカウント作成</h3>
          <div className="grid gap-4 sm:grid-cols-3">
            <div className="space-y-1">
              <label htmlFor="new-user-username" className="block text-xs font-medium">
                ユーザー名
              </label>
              <input
                id="new-user-username"
                type="text"
                required
                autoComplete="off"
                value={newUsername}
                onChange={(e) => setNewUsername(e.target.value)}
                className="w-full rounded border border-black/15 px-3 py-1.5 text-sm dark:border-white/20 dark:bg-black"
              />
            </div>

            <div className="space-y-1">
              <label htmlFor="new-user-password" className="block text-xs font-medium">
                パスワード
              </label>
              <input
                id="new-user-password"
                type="password"
                required
                autoComplete="new-password"
                value={newPassword}
                onChange={(e) => setNewPassword(e.target.value)}
                className="w-full rounded border border-black/15 px-3 py-1.5 text-sm dark:border-white/20 dark:bg-black"
              />
              <p className="text-xs text-black/60 dark:text-white/60">
                本番は 12 文字以上、開発は 8 文字以上
              </p>
            </div>

            <div className="space-y-1">
              <label htmlFor="new-user-role" className="block text-xs font-medium">
                ロール
              </label>
              <select
                id="new-user-role"
                value={newRole}
                onChange={(e) => setNewRole(e.target.value as UserRole)}
                className="w-full rounded border border-black/15 px-3 py-1.5 text-sm dark:border-white/20 dark:bg-black"
              >
                {CREATE_USER_ROLES.map((r) => (
                  <option key={r} value={r}>
                    {r}
                  </option>
                ))}
              </select>
            </div>
          </div>

          {createUserError && (
            <p className="text-sm text-red-600 dark:text-red-400">{createUserError}</p>
          )}
          {createUserMessage && (
            <p className="text-sm text-green-700 dark:text-green-400">{createUserMessage}</p>
          )}

          <div>
            <button
              type="submit"
              disabled={creatingUser}
              className="rounded bg-foreground px-4 py-1.5 text-sm text-background disabled:opacity-50"
            >
              {creatingUser ? "作成中..." : "アカウント作成"}
            </button>
          </div>
        </form>

        {users.length === 0 ? (
          <p className="text-sm text-black/60 dark:text-white/60">ユーザーはいません。</p>
        ) : (
          <>
            <div className="overflow-x-auto rounded-lg border border-black/10 dark:border-white/15">
              <table className="w-full text-left text-sm">
                <thead className="border-b border-black/10 bg-black/[0.02] text-xs text-black/60 dark:border-white/15 dark:bg-white/[0.03] dark:text-white/60">
                  <tr>
                    <th className="px-3 py-2">ユーザー名</th>
                    <th className="px-3 py-2">現在のロール</th>
                    <th className="px-3 py-2">作成日時</th>
                    <th className="px-3 py-2">ロール変更</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-black/10 dark:divide-white/10">
                  {paginatedUsers.map((u) => {
                    const draft = roleDrafts[u.id] ?? u.role;
                    const unchanged = draft === u.role;
                    const busy = updatingUserId === u.id;
                    return (
                      <tr key={u.id}>
                        <td className="px-3 py-2 font-medium">{u.username}</td>
                        <td className="px-3 py-2 font-mono text-xs">{u.role}</td>
                        <td className="px-3 py-2 text-xs text-black/70 dark:text-white/70">
                          {formatDateTime(u.created_at)}
                        </td>
                        <td className="px-3 py-2">
                          <div className="flex items-center gap-2">
                            <select
                              value={draft}
                              onChange={(e) =>
                                setRoleDrafts((prev) => ({
                                  ...prev,
                                  [u.id]: e.target.value as UserRole,
                                }))
                              }
                              className="rounded border border-black/15 px-2 py-1 text-xs dark:border-white/20 dark:bg-black"
                            >
                              {USER_ROLES.map((r) => (
                                <option key={r} value={r}>
                                  {r}
                                </option>
                              ))}
                            </select>
                            <button
                              type="button"
                              onClick={() => handleRoleChange(u)}
                              disabled={unchanged || busy}
                              className="rounded border border-black/15 px-2.5 py-1 text-xs disabled:opacity-40 dark:border-white/20"
                            >
                              {busy ? "更新中..." : "変更"}
                            </button>
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
            <Pagination
              currentPage={safeUsersPage}
              totalItems={users.length}
              pageSize={PAGE_SIZE}
              onPageChange={setUsersPage}
              ariaLabel="ユーザー一覧のページネーション"
            />
          </>
        )}
      </section>
    </div>
  );
}
