import Link from "next/link";
import type { Challenge } from "@/lib/types";

export function ChallengeCard({ challenge }: { challenge: Challenge }) {
  return (
    <Link
      href={`/challenges/${challenge.id}`}
      className="block rounded-lg border border-black/10 p-4 transition hover:border-black/30 dark:border-white/15 dark:hover:border-white/30"
    >
      <h3 className="text-lg font-semibold">{challenge.title}</h3>
      <div className="mt-2 flex flex-wrap gap-2 text-sm text-black/60 dark:text-white/60">
        <span className="rounded bg-black/5 px-2 py-0.5 dark:bg-white/10">
          {challenge.category}
        </span>
        <span className="rounded bg-black/5 px-2 py-0.5 dark:bg-white/10">
          {challenge.difficulty}
        </span>
        <span className="rounded bg-black/5 px-2 py-0.5 dark:bg-white/10">
          {challenge.type}
        </span>
      </div>
    </Link>
  );
}
