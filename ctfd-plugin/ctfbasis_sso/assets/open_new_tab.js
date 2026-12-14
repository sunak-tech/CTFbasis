(function () {
  "use strict";

  function isCTFbasisLoginLink(anchor) {
    if (!anchor || !anchor.getAttribute("href")) {
      return false;
    }
    try {
      var url = new URL(anchor.href, window.location.href);
      return url.origin === window.location.origin && url.pathname === "/ctfbasis/login";
    } catch (_) {
      return false;
    }
  }

  function applyNewTab(anchor) {
    anchor.setAttribute("target", "_blank");
    var existing = (anchor.getAttribute("rel") || "").split(/\s+/).filter(Boolean);
    if (existing.indexOf("noopener") === -1) existing.push("noopener");
    if (existing.indexOf("noreferrer") === -1) existing.push("noreferrer");
    anchor.setAttribute("rel", existing.join(" "));
  }

  function tagAllLinks(root) {
    var anchors = root.querySelectorAll("a[href]");
    for (var i = 0; i < anchors.length; i++) {
      if (isCTFbasisLoginLink(anchors[i])) {
        applyNewTab(anchors[i]);
      }
    }
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", function () {
      tagAllLinks(document);
    });
  } else {
    tagAllLinks(document);
  }

  // CTFd の問題モーダルなど動的に描画される Markdown リンクにも対応する
  document.addEventListener(
    "click",
    function (event) {
      if (!event.target || typeof event.target.closest !== "function") {
        return;
      }
      var anchor = event.target.closest("a[href]");
      if (anchor && isCTFbasisLoginLink(anchor)) {
        applyNewTab(anchor);
      }
    },
    true
  );
})();
