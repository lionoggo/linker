import { useState } from "react";
import { Loader2, Plus } from "lucide-react";
import { api } from "../api";
import { useT } from "../i18n";
import { Modal, Segmented, useToast } from "./ui";
import { changeText } from "../errors";
import { RuleSets } from "./RuleSets";
import { Modules } from "./Modules";
import { SubRules } from "./SubRules";
import { TemporaryRules } from "./TemporaryRules";

export function RuleLists({ onClose, onChanged, source }: { onClose: () => void; onChanged: () => void; source?: string }) {
  const { t } = useT();
  const toast = useToast();
  const [tab, setTab] = useState<"lists" | "modules" | "sub" | "temporary">(source?.startsWith("module:") ? "modules" : source?.startsWith("sub_rules:") ? "sub" : source ? "temporary" : "lists");
  const [removing, setRemoving] = useState<string>();
  const [adding, setAdding] = useState(false);
  const [url, setURL] = useState("");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [nonce, setNonce] = useState(0);
  const subscribe = async () => {
    if (!url.trim() || busy) return;
    setBusy(true);
    try {
      await api.addRuleList(url.trim(), "off", name.trim() || undefined);
      toast.ok(t("chg.rulelist.subscribed", { name: name.trim() || t("rules.src.list") }));
      setAdding(false); setURL(""); setName(""); setNonce((n) => n + 1); onChanged();
    } catch (e) { toast.fail(e); }
    finally { setBusy(false); }
  };
  const unsubscribe = async () => {
    if (!removing || busy) return;
    setBusy(true);
    try {
      toast.ok(changeText(await api.removeRuleList(removing), t));
      setRemoving(undefined); setNonce((n) => n + 1); onChanged();
    } catch (e) { toast.fail(e); }
    finally { setBusy(false); }
  };
  return <>
    <Modal side title={t("ruleedit.manage")} onClose={onClose}>
      <div className="space-y-4" data-rule-lists>
        <div data-rule-source-tabs><Segmented value={tab} onChange={setTab} options={[{ value: "lists", label: t("ruleedit.listTab") }, { value: "modules", label: t("mod.title") }, { value: "sub", label: t("sub2.title") }, { value: "temporary", label: t("temp.title") }]} /></div>
        {tab === "lists" && <>
          <p className="text-[12px] leading-relaxed text-muted">{t("ruleedit.listsHint")}</p>
          <button className="btn-primary" onClick={() => setAdding((v) => !v)}><Plus size={14} />{t("ruleedit.subscribe")}</button>
          {adding && <form className="space-y-3 rounded-lg border border-line p-3" onSubmit={(e) => { e.preventDefault(); subscribe(); }}>
            <label className="block"><span className="label">{t("ruleedit.listURL")}</span><input className="field mt-1.5 w-full" value={url} onChange={(e) => setURL(e.target.value)} aria-label={t("ruleedit.listURL")} autoFocus spellCheck={false} /></label>
            <label className="block"><span className="label">{t("ruleedit.listName")}</span><input className="field mt-1.5 w-full" value={name} onChange={(e) => setName(e.target.value)} aria-label={t("ruleedit.listName")} /></label>
            <button className="btn-primary" disabled={busy || !url.trim()}>{busy && <Loader2 size={13} className="animate-spin" />}{t("ruleedit.subscribe")}</button>
          </form>}
          <RuleSets key={nonce} onChanged={onChanged} onRemoveList={setRemoving} />
        </>}
        {tab === "modules" && <Modules onChanged={onChanged} />}
        {tab === "sub" && <SubRules onChanged={onChanged} />}
        {tab === "temporary" && <TemporaryRules onChanged={onChanged} showEmpty />}
      </div>
    </Modal>
    {removing && <Modal title={t("ruleedit.unsubscribeName", { name: removing })} onClose={() => !busy && setRemoving(undefined)} footer={<><button className="btn-ghost" disabled={busy} onClick={() => setRemoving(undefined)}>{t("route.cancel")}</button><button className="btn-primary" disabled={busy} onClick={unsubscribe}>{busy && <Loader2 size={13} className="animate-spin" />}{t("ruleedit.unsubscribe")}</button></>}><p className="text-[13px] leading-relaxed">{t("ruleedit.unsubscribeHint")}</p></Modal>}
  </>;
}
