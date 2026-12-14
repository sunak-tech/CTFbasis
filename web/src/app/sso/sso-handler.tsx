"use client";

import { useEffect, useRef, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import Link from "next/link";
import { loginWithCTFdSSO } from "@/lib/auth";

export const SAFE_NEXT_RE = /^\/(challenges(\/[0-9a-fA-F-]+)?|instances)$/;

function resolveNextPath(raw: string | null): string {
  if (!raw) return "/challenges";
  return SAFE_NEXT_RE.test(raw) ? raw : "/challenges";
}

// CTFd側プラグイン（ctfd-plugin/ctfbasis_sso、docs/ctfd-sso-contract.md参照）が発行した
// 署名付きURLからの遷移を受け取り、検証OKならログイン状態にして遷移先（既定 /challenges）へ。
export function SSOHandler() {
  const router = useRouter();
  const searchParams = useSearchParams();
  const [error, setError] = useState<string | null>(null);
  const submittedRef = useRef(false);

  useEffect(() => {
    if (submittedRef.current) return;
    submittedRef.current = true;

    const ctfdUserIdRaw = searchParams.get("ctfd_user_id");
    const username = searchParams.get("username");
    const timestampRaw = searchParams.get("timestamp");
    const nonce = searchParams.get("nonce");
    const signature = searchParams.get("signature");
    const targetPath = resolveNextPath(searchParams.get("next"));

    if (!ctfdUserIdRaw || !username || !timestampRaw || !nonce || !signature) {
      // CTFd側が署名付きの5パラメータを揃えて遷移させてくる前提のページ。
      // マウント後に一度だけ検証してエラー表示に倒す意図的なガード。
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setError("パラメータが不足しています。CTFd側から正しいリンクでアクセスしてください。");
      return;
    }

    const ctfdUserId = Number(ctfdUserIdRaw);
    const timestamp = Number(timestampRaw);
    if (
      !Number.isInteger(ctfdUserId) ||
      ctfdUserId <= 0 ||
      !Number.isInteger(timestamp) ||
      timestamp <= 0
    ) {
      setError("パラメータの形式が不正です。CTFd側から正しいリンクでアクセスしてください。");
      return;
    }

    loginWithCTFdSSO({
      ctfd_user_id: ctfdUserId,
      username,
      timestamp,
      nonce,
      signature,
    })
      .then(() => {
        router.replace(targetPath);
      })
      .catch((err: unknown) => {
        setError(err instanceof Error ? err.message : "ログインに失敗しました");
      });
  }, [searchParams, router]);

  if (error) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center">
        <p className="text-sm text-red-600 dark:text-red-400">{error}</p>
        <Link href="/login" className="text-sm text-blue-600 underline dark:text-blue-400">
          通常のログインへ
        </Link>
      </div>
    );
  }

  return (
    <div className="flex flex-1 items-center justify-center p-8">
      <p className="text-sm text-black/60 dark:text-white/60">CTFdアカウントでログイン中...</p>
    </div>
  );
}
