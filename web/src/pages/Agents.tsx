import { useEffect, useState } from "react";
import { copyText } from "../clipboard";
import { Bot, Check, Copy, Plug, Sparkles, Terminal } from "lucide-react";
import { useT, type Lang } from "../i18n";
import { PageHeader, Segmented } from "../components/ui";
import { AssistantChat } from "../components/Assistant";
import { api } from "../api";

// [English, Simplified, Traditional, command]
const examples: [string, string, string, string][] = [
  ["See what is going on", "看看现在的状态", "看看現在的狀態", "linker status"],
  ["Find the fastest node", "找最快的节点", "找最快的節點", "linker node test --group Proxy"],
  ["Switch a group", "切换节点", "切換節點", 'linker group select --group Proxy --member "US 01"'],
  ["Route one app through a node", "让某个 App 走指定线路", "讓某個 App 走指定線路", 'linker rule add --rule "PROCESS-NAME,Cursor,Proxy"'],
  ["Explain a route", "解释为什么走这条线", "解釋為什麼走這條線", "linker route explain --host api.openai.com --process Cursor"],
  ["See live connections", "查看实时连接", "查看即時連線", "linker conn list"],
  ["Preview any change", "先预演再执行", "先模擬，再執行", "linker mode set --mode global --dry-run"],
  ["Everything, as JSON", "所有命令的说明（JSON）", "所有命令的說明（JSON）", "linker schema"],
  ["Install the skill for Claude Code / Codex", "为 Claude Code / Codex 安装 skill", "為 Claude Code / Codex 安裝 skill", "linker skill install"],
];

// [English, Simplified, Traditional]
const features: [string, string, string][] = [
  ["JSON output whenever stdout is not a terminal", "非终端时自动输出 JSON", "不在終端機時自動輸出 JSON"],
  ["Structured errors with a suggestion and retryable flag", "结构化错误：含建议和是否可重试", "結構化錯誤：含建議和是否可重試"],
  ["Distinct exit codes (10 = dry run ok)", "每类错误有独立退出码（10 = 预演成功）", "每類錯誤有獨立的結束代碼（10 = 模擬執行成功）"],
  ["--dry-run on every change", "每个修改都支持 --dry-run", "每個修改都支援 --dry-run"],
  ["Profile edits locked by revision", "配置修改带版本号，防止互相覆盖", "設定檔修改帶版本號，避免互相覆蓋"],
  ['route explain answers "why does this go there?"', "route explain 回答“为什么走这条线”", "route explain 回答「為什麼走這條線」"],
];

const setupURL = "https://raw.githubusercontent.com/chenhg5/linker/main/docs/agent-setup.md";

function promptText(lang: Lang) {
  if (lang === "zh")
    return `请阅读 ${setupURL} ，按里面的步骤接入 Linker（找到或安装 linker 命令行、安装 Linker skill）。完成后运行 linker status，告诉我结果和你现在能帮我做什么。`;
  if (lang === "zh-TW")
    return `請閱讀 ${setupURL} ，按照裡面的步驟連接 Linker（找到或安裝 linker 命令列工具、安裝 Linker skill）。完成後執行 linker status，告訴我結果，以及你現在能幫我做什麼。`;
  return `Read ${setupURL} and follow it to connect to Linker (find or install the linker CLI, install the Linker skill). When done, run linker status and tell me the result and what you can do for me now.`;
}

// pick chooses the text for the language from [English, Simplified, Traditional].
const pick = (lang: Lang, en: string, zh: string, tw: string) => ({ en, zh, "zh-TW": tw })[lang];

function ConnectCard() {
  const { t, lang } = useT();
  const [copied, setCopied] = useState(false);
  const text = promptText(lang);
  return (
    <section className="card relative overflow-hidden p-5">
      <div className="pointer-events-none absolute -end-20 -top-24 h-64 w-64 rounded-full bg-accent/10 blur-3xl" />
      <div className="relative flex items-center gap-2">
        <Sparkles size={16} className="text-accent" />
        <h2 className="text-[15px] font-semibold">{t("ag.connect")}</h2>
      </div>
      <p className="relative mt-1 text-[12px] text-muted">{t("ag.connectBody")}</p>
      <div className="relative mt-3 rounded-lg border border-line bg-bg/60 p-3">
        <p className="selectable text-[13px] leading-relaxed">{text}</p>
        <div className="mt-3 flex justify-end">
          <button
            className="btn-primary"
            onClick={async () => {
              if (await copyText(text)) {
                setCopied(true);
                setTimeout(() => setCopied(false), 1800);
              }
            }}
          >
            {copied ? <Check size={13} /> : <Copy size={13} />} {copied ? t("ag.copied") : t("ag.copy")}
          </button>
        </div>
      </div>
      <ol className="relative mt-3 grid gap-2 text-[12px] text-muted sm:grid-cols-3">
        <li>1. {t("ag.step1")}</li>
        <li>2. {t("ag.step2")}</li>
        <li>3. {t("ag.step3")}</li>
      </ol>
    </section>
  );
}

const tabKey = "linker.assistant.tab";

export default function Agents() {
  const { t } = useT();
  const [tab, setTab] = useState<"chat" | "connect">(() => {
    try {
      return localStorage.getItem(tabKey) === "connect" ? "connect" : "chat";
    } catch {
      return "chat";
    }
  });
  const [web, setWeb] = useState(false);
  useEffect(() => {
    api.appInfo().then((a) => setWeb(!!a?.web));
  }, []);
  const pick = (v: "chat" | "connect") => {
    setTab(v);
    try {
      localStorage.setItem(tabKey, v);
    } catch {
      // the tab is a convenience; it just isn't remembered
    }
  };
  return (
    <>
      <PageHeader title={t("ag.title")} subtitle={tab === "chat" ? t("asst.subtitle") : t("ag.subtitle")}>
        <Segmented
          value={tab}
          options={[
            { value: "chat", label: t("asst.tabChat") },
            { value: "connect", label: t("asst.tabConnect") },
          ]}
          onChange={pick}
        />
      </PageHeader>
      {tab === "chat" ? (
        <div className="mx-auto flex min-h-0 w-full max-w-[1040px] flex-1 flex-col px-10 pb-6">
          <AssistantChat web={web} />
        </div>
      ) : (
        <ConnectAgents />
      )}
    </>
  );
}

function ConnectAgents() {
  const { t, lang } = useT();
  return (
    <>
      <div className="flex-1 space-y-4 overflow-y-auto px-10 pb-10">
        <ConnectCard />
        <section className="card p-5">
          <div className="flex items-center gap-2">
            <Plug size={16} className="text-accent" />
            <h2 className="text-[14px] font-semibold">{t("ag.mcp")}</h2>
          </div>
          <p className="mt-1 text-[12px] text-muted">{t("ag.mcpBody")}</p>
          <code className="selectable mt-3 block rounded-lg bg-fg/[0.04] px-3 py-2 font-mono text-[12px]">claude mcp add linker -- linker mcp</code>
        </section>
        <section className="card p-5">
          <div className="flex items-center gap-2">
            <Bot size={16} className="text-accent" />
            <h2 className="text-[14px] font-semibold">{t("ag.built")}</h2>
          </div>
          <ul className="mt-3 grid gap-2 text-[13px] text-fg/85 sm:grid-cols-2">
            {features.map(([en, cn, tw]) => (
              <li key={en}>• {pick(lang, en, cn, tw)}</li>
            ))}
          </ul>
        </section>
        <section className="card overflow-hidden">
          <div className="flex items-center gap-2 border-b border-line px-4 py-2.5">
            <Terminal size={14} className="text-muted" />
            <h2 className="text-[14px] font-semibold">{t("ag.try")}</h2>
          </div>
          <div className="divide-y divide-line/60">
            {examples.map(([en, cn, tw, cmd]) => (
              <div key={cmd} className="flex items-center gap-4 px-4 py-2.5">
                <div className="w-56 shrink-0 text-muted">{pick(lang, en, cn, tw)}</div>
                <code className="selectable min-w-0 flex-1 truncate font-mono text-[12px]">{cmd}</code>
              </div>
            ))}
          </div>
        </section>
      </div>
    </>
  );
}
