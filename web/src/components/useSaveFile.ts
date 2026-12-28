import { api } from "../api";
import { useT } from "../i18n";
import { useToast } from "./ui";

// useSaveFile saves a file the UI made and says where it went: in the app
// the system's Save dialog picks the place and the toast offers to show
// the file in its folder; in a browser it is a download.
export function useSaveFile() {
  const { t } = useT();
  const toast = useToast();
  return async (filename: string, content: string | Blob): Promise<boolean> => {
    const r = await api.saveFile(filename, content);
    if (r.canceled) return false;
    if (r.path) {
      const path = r.path;
      toast.ok(t("save.saved", { path }), {
        action: { label: t("save.reveal"), run: () => void api.revealFile(path).catch(toast.fail) },
      });
    } else toast.ok(t("save.downloaded", { file: filename }));
    return true;
  };
}
