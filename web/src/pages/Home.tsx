import { useState } from "react";
import { ClipboardPaste, FileCode2, Power, Rss } from "lucide-react";
import { useApp } from "../state";
import { useT } from "../i18n";
import { AddSubscriptionDialog, ImportDialog } from "../components/dialogs";
import { MigrationDialog } from "../components/MigrationDialog";
import { Onboarding } from "../components/Onboarding";
import { setGuideState, showGuide } from "../onboarding";
import { PageLoad } from "../components/ui";
import { HomeGrid } from "../home/HomeGrid";
import { useTrackLastMode } from "../home/lastMode";

// Home: the first-run guide, the welcome screen while there are no lines,
// then the cards people arranged (src/home, docs/home.md).
export default function Home() {
  const { status, refresh } = useApp();
  const { t } = useT();
  const [dialog, setDialog] = useState<"import" | "sub" | "migration">();
  const [subURL, setSubURL] = useState("");
  const [, setGuideTick] = useState(0);
  useTrackLastMode(status?.mode);
  if (!status)
    return (
      <div className="mx-auto flex min-h-0 w-full max-w-[1040px] flex-1 flex-col overflow-hidden px-8 pb-6 pt-10">
        <PageLoad shape="home" onRetry={refresh} />
      </div>
    );

  if (showGuide(status)) {
    return (
      <Onboarding
        onExit={(state) => {
          setGuideState(state);
          setGuideTick((n) => n + 1);
        }}
      />
    );
  }

  if (status.nodes === 0) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center px-10 pb-16 text-center">
        <div className="drag absolute inset-x-0 top-0 h-10" />
        <div className="flex h-20 w-20 items-center justify-center rounded-full bg-soft/30 text-accent">
          <Power size={34} strokeWidth={2.2} />
        </div>
        <h1 className="mt-6 text-[26px] font-semibold tracking-tight">{t("home.welcome")}</h1>
        <p className="mt-2 max-w-md text-[14px] leading-relaxed text-muted">{t("home.welcomeBody")}</p>
        <div className="mt-8 flex gap-3">
          <button className="btn-primary h-10 px-5 text-[14px]" onClick={() => setDialog("import")}>
            <ClipboardPaste size={15} /> {t("home.pasteLink")}
          </button>
          <button className="btn-ghost h-10 px-5 text-[14px]" onClick={() => setDialog("sub")}>
            <Rss size={15} /> {t("home.addSub")}
          </button>
        </div>
        <button className="mt-3 inline-flex items-center gap-1.5 text-[13px] text-accent2 hover:underline" onClick={() => setDialog("import")}>
          <FileCode2 size={14} /> {t("home.importClash")}
        </button>
        <p className="mt-6 text-[12px] text-muted">{t("home.welcomeHint")}</p>
        <button className="mt-4 text-[13px] text-accent2 hover:underline" onClick={() => setDialog("migration")}>{t("migration.entry")}</button>
        {dialog === "import" && <ImportDialog onClose={() => setDialog(undefined)} onDone={() => (setDialog(undefined), refresh())} onSubscribe={(u) => (setSubURL(u), setDialog("sub"))} />}
        {dialog === "sub" && <AddSubscriptionDialog initialURL={subURL} onClose={() => (setDialog(undefined), setSubURL(""))} onDone={() => (setDialog(undefined), setSubURL(""), refresh())} />}
        {dialog === "migration" && <MigrationDialog onClose={() => setDialog(undefined)} onDone={() => {setDialog(undefined);refresh();}} />}
      </div>
    );
  }

  return <HomeGrid />;
}
