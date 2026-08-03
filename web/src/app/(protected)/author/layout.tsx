"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { getRole } from "@/lib/auth";

export default function AuthorLayout({ children }: { children: React.ReactNode }) {
  const router = useRouter();
  const [allowed, setAllowed] = useState(false);

  useEffect(() => {
    const role = getRole();
    if (role !== "author" && role !== "admin") {
      router.replace("/challenges");
      return;
    }
    // role は JWTのlocalStorageから読むためクライアント専用。マウント後に
    // 確認してから初めて描画を許可する意図的なガード。
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setAllowed(true);
  }, [router]);

  if (!allowed) return null;

  return <>{children}</>;
}
