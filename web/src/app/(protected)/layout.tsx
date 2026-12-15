"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { fetchAuthConfig, getRole, isAuthenticated, logout, refreshTokens } from "@/lib/auth";

// アクセストークンは localStorage にあるためサーバー側(middleware.ts)からは
// 参照できない。そのためログインガードはこの Client Component で行う。
export default function ProtectedLayout({ children }: { children: React.ReactNode }) {
  const router = useRouter();
  const [ready, setReady] = useState(false);
  const [role, setRole] = useState<string | null>(null);
  const [isAdminHost, setIsAdminHost] = useState(false);

  useEffect(() => {
    let cancelled = false;

    async function checkAuth() {
      const authConfigPromise = fetchAuthConfig().catch(() => null);

      if (!isAuthenticated()) {
        const refreshed = await refreshTokens();
        if (cancelled) return;
        if (!refreshed || !isAuthenticated()) {
          router.replace("/login");
          return;
        }
      }
      const cfg = await authConfigPromise;
      if (cancelled) return;
      setRole(getRole());
      setIsAdminHost(cfg?.is_admin_host ?? false);
      setReady(true);
    }

    void checkAuth();
    return () => {
      cancelled = true;
    };
  }, [router]);

  if (!ready) return null;

  const isAuthorOrAdmin = isAdminHost && (role === "author" || role === "admin");
  const isAdmin = isAdminHost && role === "admin";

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
          onClick={() => {
            void logout();
          }}
          className="text-sm text-black/60 hover:text-black dark:text-white/60 dark:hover:text-white"
        >
          ログアウト
        </button>
      </header>
      <main className="flex-1 p-6">{children}</main>
    </div>
  );
}
