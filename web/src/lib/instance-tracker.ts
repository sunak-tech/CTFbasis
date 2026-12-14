// バックエンドに「自分のinstance一覧」を返すAPIが無いため、SpawnInstance
// が成功したときの {challengeId, instanceId} をここに蓄積し、/instances
// ページはこのキャッシュにあるIDだけを GET /api/instances/:id で引き直して
// 一覧表示する（このブラウザで起動した分のみ追跡できる簡易版）。
// 保存するのは ID のみで、接続情報や資格情報は一切保存しない。

const STORAGE_KEY = "ctfbasis_known_instances";

export interface KnownInstance {
  challengeId: string;
  instanceId: string;
}

export function rememberInstance(challengeId: string, instanceId: string): void {
  const known = listKnownInstances();
  if (known.some((k) => k.instanceId === instanceId)) return;
  known.push({ challengeId, instanceId });
  localStorage.setItem(STORAGE_KEY, JSON.stringify(known));
}

export function forgetInstance(instanceId: string): void {
  const known = listKnownInstances().filter((k) => k.instanceId !== instanceId);
  localStorage.setItem(STORAGE_KEY, JSON.stringify(known));
}

export function clearKnownInstances(): void {
  if (typeof window === "undefined") return;
  localStorage.removeItem(STORAGE_KEY);
}

export function listKnownInstances(): KnownInstance[] {
  if (typeof window === "undefined") return [];
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return [];
    return JSON.parse(raw) as KnownInstance[];
  } catch {
    return [];
  }
}
