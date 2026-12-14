import type { Instance } from "@/lib/types";

// 表示専用。localStorage 等への書き込みは一切行わない
// (sshPassword は初回の GetInstance レスポンスにしか乗らない値のため)。
export function ConnectionInfo({ instance }: { instance: Instance }) {
  if (!instance.connType) {
    return (
      <p className="text-sm text-black/60 dark:text-white/60">
        接続情報はまだありません（起動中の可能性があります）。
      </p>
    );
  }

  if (instance.connType === "url") {
    return (
      <div className="space-y-1">
        <p className="text-sm font-medium">接続URL</p>
        {instance.connUrl ? (
          <a
            href={instance.connUrl}
            target="_blank"
            rel="noreferrer"
            className="text-blue-600 underline dark:text-blue-400"
          >
            {instance.connUrl}
          </a>
        ) : (
          <p className="text-sm text-black/60 dark:text-white/60">準備中です。</p>
        )}
      </div>
    );
  }

  if (instance.connType === "tcp") {
    return (
      <div className="space-y-1">
        <p className="text-sm font-medium">接続先</p>
        {instance.connHost && instance.connPort ? (
          <>
            <code className="block rounded bg-black/5 px-2 py-1 text-sm dark:bg-white/10">
              nc {instance.connHost} {instance.connPort}
            </code>
            <p className="text-xs text-black/50 dark:text-white/50">
              詳しくはCTFdの問題文を確認してください。
            </p>
          </>
        ) : (
          <p className="text-sm text-black/60 dark:text-white/60">準備中です。</p>
        )}
      </div>
    );
  }

  // ssh
  return (
    <div className="space-y-2">
      <p className="text-sm font-medium">接続先</p>
      {instance.connHost && instance.connPort ? (
        <>
          <code className="block rounded bg-black/5 px-2 py-1 text-sm dark:bg-white/10">
            ssh {instance.sshUsername ?? "<username>"}@{instance.connHost} -p {instance.connPort}
          </code>
          <p className="text-xs text-black/50 dark:text-white/50">
            詳しくはCTFdの問題文を確認してください。
          </p>
        </>
      ) : (
        <p className="text-sm text-black/60 dark:text-white/60">準備中です。</p>
      )}
      {instance.sshUsername && instance.sshPassword ? (
        <div className="rounded border border-amber-300 bg-amber-50 p-2 text-sm dark:border-amber-700 dark:bg-amber-950/40">
          <p>
            username: <code>{instance.sshUsername}</code>
          </p>
          <p>
            password: <code>{instance.sshPassword}</code>
          </p>
          <p className="mt-1 text-xs text-amber-700 dark:text-amber-400">
            このパスワードは今だけ表示されます。必ずこの画面でコピーしてください。
          </p>
        </div>
      ) : (
        <p className="text-sm text-black/60 dark:text-white/60">
          認証情報は初回のみ表示されます。まだコンテナが起動中か、既に表示済みです。
        </p>
      )}
    </div>
  );
}
