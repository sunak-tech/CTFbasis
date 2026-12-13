"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { getRole, isAuthenticated, logout } from "@/lib/auth";

// アクセストークンは localStorage にあるためサーバー側(middleware.ts)からは
// 参照できない。そのためログインガードはこの Client Component で行う。
export default function ProtectedLayout({ children }: { children: React.ReactNode }) {
  const router = useRouter();
  const [ready, setReady] = useState(false);
  const [role, setRole] = useState<string | null>(null);

  useEffect(() => {
    if (!isAuthenticated()) {
      router.replace("/login");
      return;
    }
    // localStorage はクライアントでしか読めずSSR結果と食い違う(hydration
    // mismatch)ため、マウント後に確認してから初めて描画を許可する意図的なガード。
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setRole(getRole());
    setReady(true);
  }, [router]);

  if (!ready) return null;

  const isAuthorOrAdmin = role === "author" || role === "admin";
  const isAdmin = role === "admin";

  return (
    <div className="flex flex-1 flex-col">
      <header className="flex items-center justify-between border-b border-black/10 px-6 py-3 dark:border-white/15">
        <nav className="flex gap-4 text-sm font-medium">
          <Link href="/challenges">Challenges</Link>
          <Link href="/instances">Instances</Link>
          {isAuthorOrAdmin && <Link href="/author/challenges">Author</Link>}
          {isAdmin && <Link href="/admin">Admin</Link>}
        </nav>
        <button
          onClick={logout}
          className="text-sm text-black/60 hover:text-black dark:text-white/60 dark:hover:text-white"
        >
          ログアウト
        </button>
      </header>
      <main className="flex-1 p-6">{children}</main>
    </div>
  );
}
