import { Suspense } from "react";
import { SSOHandler } from "./sso-handler";

export default function SSOPage() {
  return (
    <Suspense
      fallback={
        <div className="flex flex-1 items-center justify-center p-8">
          <p className="text-sm text-black/60 dark:text-white/60">確認しています...</p>
        </div>
      }
    >
      <SSOHandler />
    </Suspense>
  );
}
