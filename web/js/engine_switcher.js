(function () {
  const switcher = document.getElementById("engine-switcher");
  if (!switcher) return;

  let currentEngine = "antigravity";

  function applySettingsCopyForEngine(eng) {
    const isCodex = eng === "codex";
    const isOpenCode = eng === "opencode";
    const rescanSpan = document.querySelector("#btn-rescan-gateway span");
    if (rescanSpan) {
      rescanSpan.textContent = isCodex ? "重新嗅探 Codex 实例" : isOpenCode ? "检查 OpenCode 连接" : "重新嗅探 Antigravity 实例";
    }
    const modelsNote = document.getElementById("settings-models-note");
    if (modelsNote) {
      modelsNote.textContent = isCodex
        ? "新对话默认使用首选 Codex 模型，已有对话自动同步 Codex 桌面端模型与思考档位；长按模型按钮可两级选模型与思考强度。"
        : isOpenCode
          ? "使用 OpenCode 的原生会话、模型目录与思考档位。"
          : "新对话默认使用首选模型，已有对话自动同步电脑端最新模型；短按模型按钮切换首选与次选，长按可任选模型。";
    }
    const extFooter = document.getElementById("settings-extensions-footer");
    if (extFooter) {
      extFooter.textContent = isCodex
        ? "配置 Codex 审批与沙箱权限模式，管理 MCP 服务器、Skills、记忆规则与已安装插件。"
        : isOpenCode
          ? "会话、消息与模型由本机 OpenCode 服务处理。"
          : "配置 Agent 权限模式、查看 MCP 工具与技能，并按需开启智能辅助与智能翻译。";
    }
    switcher.value = eng;
    const navBrand = document.querySelector(".nav-brand-title");
    if (navBrand) {
      navBrand.textContent = isCodex ? "Codex" : isOpenCode ? "OpenCode" : "MultiAgent";
    }
  }

  function applyUI(eng) {
    currentEngine = eng === "codex" || eng === "opencode" ? eng : "antigravity";
    document.documentElement.setAttribute("data-engine", currentEngine);
    switcher.value = currentEngine;
    applySettingsCopyForEngine(currentEngine);
  }

  function clearCrossEngineCaches(nextEng) {
    try {
      const prevKey = currentEngine === "antigravity" ? "agy" : currentEngine;
      const nextKey = nextEng === "antigravity" ? "agy" : nextEng;
      for (const slot of [1, 2]) {
        const curFav = localStorage.getItem(`agy_favorite_model_${slot}`);
        if (curFav) localStorage.setItem(`mgy_fav_${prevKey}_${slot}`, curFav);
        const restored = localStorage.getItem(`mgy_fav_${nextKey}_${slot}`);
        if (restored) {
          localStorage.setItem(`agy_favorite_model_${slot}`, restored);
        } else {
          localStorage.removeItem(`agy_favorite_model_${slot}`);
        }
      }
      localStorage.removeItem("agy_model_catalog");
    } catch (_) {}
  }

  async function switchEngine(eng) {
    if (eng === currentEngine) return;
    clearCrossEngineCaches(eng);
    applyUI(eng);
    try {
      await fetch("/gateway/engine", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ engine: eng }),
      });
    } catch (_) {}
    location.reload();
  }

  switcher.addEventListener("change", () => switchEngine(switcher.value));

  fetch("/gateway/engine")
    .then((r) => (r.ok ? r.json() : null))
    .then((d) => {
      if (d && d.engine) applyUI(d.engine);
    })
    .catch(() => {});
})();
