const PHASE_STYLES: Record<string, string> = {
  creating: "bg-yellow-100 text-yellow-800 dark:bg-yellow-900/40 dark:text-yellow-300",
  running: "bg-green-100 text-green-800 dark:bg-green-900/40 dark:text-green-300",
  terminating: "bg-gray-100 text-gray-700 dark:bg-gray-800 dark:text-gray-300",
  terminated: "bg-gray-100 text-gray-500 dark:bg-gray-800 dark:text-gray-400",
  failed: "bg-red-100 text-red-800 dark:bg-red-900/40 dark:text-red-300",
};

export function InstanceStatusBadge({ phase }: { phase: string }) {
  const style = PHASE_STYLES[phase] ?? "bg-gray-100 text-gray-700 dark:bg-gray-800 dark:text-gray-300";
  return (
    <span className={`inline-block rounded px-2 py-0.5 text-xs font-medium ${style}`}>
      {phase}
    </span>
  );
}
