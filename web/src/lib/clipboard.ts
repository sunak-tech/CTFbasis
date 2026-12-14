export function ctfdDeepLinkPath(challengeId: string): string {
  return `/ctfbasis/login?next=/challenges/${challengeId}`;
}

export function ctfdDeepLinkMarkdown(challengeId: string): string {
  return `[問題環境を開く](${ctfdDeepLinkPath(challengeId)})`;
}

/**
 * クリップボードへテキストをコピーする。
 * ローカル HTTP (例: http://portal.127.0.0.1.nip.io:8080) では
 * navigator.clipboard が制限されることがあるため textarea フォールバックを備える。
 */
export async function copyToClipboard(text: string): Promise<boolean> {
  if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // 非セキュアコンテキストや権限エラー時はフォールバックへ
    }
  }

  if (typeof document === "undefined") {
    return false;
  }

  const textarea = document.createElement("textarea");
  textarea.value = text;
  textarea.setAttribute("readonly", "");
  textarea.style.position = "fixed";
  textarea.style.opacity = "0";
  textarea.style.pointerEvents = "none";
  document.body.appendChild(textarea);
  textarea.select();
  try {
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    document.body.removeChild(textarea);
  }
}
