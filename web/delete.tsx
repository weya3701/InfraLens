import { Trash2 } from "lucide-react";
import { type Doc, groups, index, names, removal } from "./core";
import { Modal } from "./editor";

/** Confirms a deletion after listing everything else it changes. */
export function DeleteDialog({
  doc,
  id,
  close,
  confirm,
}: {
  doc: Doc;
  id: string;
  close: () => void;
  confirm: () => void;
}) {
  const { types, label } = index(doc);
  const { deleted, unlinked } = removal(doc, id);
  return (
    <Modal
      title={"刪除" + groups[types[id]] + "「" + label(id) + "」"}
      close={close}
    >
      <div className="scroll impact">
        {!deleted.length && !unlinked.length && (
          <p>沒有其他項目引用它，只會刪除這一項。</p>
        )}
        {deleted.length > 0 && (
          <>
            <b>一併刪除（{deleted.length} 項）</b>
            <small>這些項目必須依附於被刪除的項目，無法單獨保留。</small>
            <ul aria-label="一併刪除">
              {deleted.map((a) => (
                <li key={a.id}>
                  <span>{groups[a.group]}</span>
                  {label(a.id)}
                </li>
              ))}
            </ul>
          </>
        )}
        {unlinked.length > 0 && (
          <>
            <b>保留並解除引用（{unlinked.length} 項）</b>
            <small>項目會保留，只移除下列欄位中的引用。</small>
            <ul aria-label="解除引用">
              {unlinked.map((a) => (
                <li key={a.id}>
                  <span>{groups[a.group]}</span>
                  {label(a.id)}
                  <em>{a.fields.map((k) => names[k]).join("、")}</em>
                </li>
              ))}
            </ul>
          </>
        )}
      </div>
      <footer>
        <button onClick={close}>取消</button>
        <button className="primary" onClick={confirm}>
          <Trash2 />
          {deleted.length
            ? "刪除共 " + (deleted.length + 1) + " 項"
            : "確定刪除"}
        </button>
      </footer>
    </Modal>
  );
}
