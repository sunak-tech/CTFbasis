"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { fetchAuthConfig, getRole } from "@/lib/auth";

export default function AuthorLayout({ children }: { children: React.ReactNode }) {
  const router = useRouter();
  const [allowed, setAllowed] = useState(false);

  useEffect(() => {
    let cancelled = false;

    async function checkAccess() {
      const role = getRole();
      if (role !== "author" && role !== "admin") {
        router.replace("/challenges");
        return;
      }

      try {
        const cfg = await fetchAuthConfig();
        if (cancelled) return;
        if (!cfg.is_admin_host) {
          router.replace("/challenges");
          return;
        }
        setAllowed(true);
      } catch {
        if (!cancelled) {
          router.replace("/challenges");
        }
      }
    }

    void checkAccess();
    return () => {
      cancelled = true;
    };
  }, [router]);

  if (!allowed) return null;

  return <>{children}</>;
}
