import { useEffect, useState } from "react";
import { Plus, Trash2, UserPlus } from "lucide-react";
import { Modal } from "./editor";
import { Resources } from "./catalog";
import { DeviceKinds } from "./kinds";
import { ApiTokens } from "./tokens";
import {
  db,
  roleTerms,
  type Account,
  type Customer,
  type Member,
  type Role,
  type User,
} from "./db";

const memberRoles: Role[] = ["viewer", "editor", "approver"];

function useTask() {
  const [error, fail] = useState("");
  const [busy, wait] = useState(false);
  async function run<T>(task: () => Promise<T>) {
    wait(true);
    fail("");
    try {
      return await task();
    } catch (e) {
      fail(e instanceof Error ? e.message : String(e));
    } finally {
      wait(false);
    }
  }
  return { error, busy, run };
}

function Users({ me }: { me: User }) {
  const [users, setUsers] = useState<Account[]>();
  const [form, setForm] = useState({
    username: "",
    displayName: "",
    password: "",
    admin: false,
  });
  const [reset, setReset] = useState<{ id: string; password: string }>();
  const { error, busy, run } = useTask();
  const refresh = () => run(async () => setUsers(await db.users()));
  useEffect(() => {
    refresh();
  }, []);
  const update = (id: string, patch: Parameters<typeof db.updateUser>[1]) =>
    run(async () => {
      await db.updateUser(id, patch);
      setUsers(await db.users());
    });
  return (
    <>
      <form
        className="admin-form"
        onSubmit={(e) => {
          e.preventDefault();
          run(async () => {
            await db.createUser(form);
            setForm({
              username: "",
              displayName: "",
              password: "",
              admin: false,
            });
            setUsers(await db.users());
          });
        }}
      >
        <label>
          帳號
          <input
            name="new-username"
            value={form.username}
            onChange={(e) => setForm({ ...form, username: e.target.value })}
            required
            pattern="[a-z0-9][a-z0-9._\-]{2,63}"
            title="3 至 64 個小寫英數字，可用 . _ -"
          />
        </label>
        <label>
          顯示名稱
          <input
            name="new-display-name"
            value={form.displayName}
            onChange={(e) => setForm({ ...form, displayName: e.target.value })}
            required
          />
        </label>
        <label>
          初始密碼
          <input
            name="new-password"
            type="password"
            autoComplete="new-password"
            minLength={10}
            value={form.password}
            onChange={(e) => setForm({ ...form, password: e.target.value })}
            required
          />
        </label>
        <label className="inline">
          <input
            type="checkbox"
            checked={form.admin}
            onChange={(e) => setForm({ ...form, admin: e.target.checked })}
          />
          系統管理員
        </label>
        <button className="outline" disabled={busy}>
          <UserPlus />
          建立帳號
        </button>
      </form>
      {error && (
        <p role="alert" className="db-error">
          {error}
        </p>
      )}
      <table className="admin-table">
        <thead>
          <tr>
            <th>帳號</th>
            <th>名稱</th>
            <th>權限</th>
            <th>狀態</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {(users || []).map((u) => (
            <tr key={u.id} className={u.disabled ? "muted" : ""}>
              <td>{u.username}</td>
              <td>{u.displayName}</td>
              <td>{u.admin ? "管理員" : "一般"}</td>
              <td>{u.disabled ? "已停用" : "啟用"}</td>
              <td className="row-actions">
                {reset?.id === u.id ? (
                  <form
                    onSubmit={(e) => {
                      e.preventDefault();
                      update(u.id, { password: reset.password }).then(() =>
                        setReset(undefined),
                      );
                    }}
                  >
                    <input
                      type="password"
                      aria-label={"新密碼 " + u.username}
                      autoComplete="new-password"
                      minLength={10}
                      required
                      value={reset.password}
                      onChange={(e) =>
                        setReset({ id: u.id, password: e.target.value })
                      }
                    />
                    <button disabled={busy}>設定</button>
                    <button type="button" onClick={() => setReset(undefined)}>
                      取消
                    </button>
                  </form>
                ) : (
                  <>
                    <button
                      disabled={busy}
                      onClick={() => setReset({ id: u.id, password: "" })}
                    >
                      重設密碼
                    </button>
                    {u.id !== me.id && (
                      <>
                        <button
                          disabled={busy}
                          onClick={() => update(u.id, { admin: !u.admin })}
                        >
                          {u.admin ? "取消管理員" : "設為管理員"}
                        </button>
                        <button
                          disabled={busy}
                          onClick={() =>
                            update(u.id, { disabled: !u.disabled })
                          }
                        >
                          {u.disabled ? "啟用" : "停用"}
                        </button>
                      </>
                    )}
                  </>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <small className="hint">
        停用帳號或重設密碼會立即登出該帳號的所有工作階段。
      </small>
    </>
  );
}

function Members() {
  const [customers, setCustomers] = useState<Customer[]>();
  const [users, setUsers] = useState<Account[]>([]);
  const [customer, setCustomer] = useState("");
  const [members, setMembers] = useState<Member[]>([]);
  const [add, setAdd] = useState<{ userId: string; role: Role }>({
    userId: "",
    role: "viewer",
  });
  const { error, busy, run } = useTask();
  useEffect(() => {
    run(async () => {
      const [c, u] = await Promise.all([db.customers(), db.users()]);
      setCustomers(c);
      setUsers(u);
      if (c.length) {
        setCustomer(c[0].id);
        setMembers(await db.members(c[0].id));
      }
    });
  }, []);
  const reload = async (id = customer) => setMembers(await db.members(id));
  const candidates = users.filter(
    (u) => !u.admin && !u.disabled && !members.some((m) => m.userId === u.id),
  );
  if (customers && !customers.length)
    return <p>尚無客戶，請先從「資料庫」登錄機台。</p>;
  return (
    <>
      <label>
        客戶
        <select
          name="customer"
          value={customer}
          onChange={(e) => {
            setCustomer(e.target.value);
            run(() => reload(e.target.value));
          }}
        >
          {(customers || []).map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}（{c.machines} 台機台）
            </option>
          ))}
        </select>
      </label>
      {error && (
        <p role="alert" className="db-error">
          {error}
        </p>
      )}
      <table className="admin-table">
        <thead>
          <tr>
            <th>成員</th>
            <th>角色</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {members.map((m) => (
            <tr key={m.userId} className={m.disabled ? "muted" : ""}>
              <td>
                {m.displayName} <small>{m.username}</small>
              </td>
              <td>
                <select
                  aria-label={"角色 " + m.username}
                  value={m.role}
                  disabled={busy}
                  onChange={(e) =>
                    run(async () => {
                      await db.setMember(
                        customer,
                        m.userId,
                        e.target.value as Role,
                      );
                      await reload();
                    })
                  }
                >
                  {memberRoles.map((r) => (
                    <option key={r} value={r}>
                      {roleTerms[r]}
                    </option>
                  ))}
                </select>
              </td>
              <td className="row-actions">
                <button
                  title={"移除 " + m.username}
                  disabled={busy}
                  onClick={() =>
                    run(async () => {
                      await db.removeMember(customer, m.userId);
                      await reload();
                    })
                  }
                >
                  <Trash2 />
                </button>
              </td>
            </tr>
          ))}
          {!members.length && (
            <tr>
              <td colSpan={3}>
                <small>尚無成員。系統管理員可存取所有客戶，不需加入。</small>
              </td>
            </tr>
          )}
        </tbody>
      </table>
      <form
        className="admin-form"
        onSubmit={(e) => {
          e.preventDefault();
          run(async () => {
            await db.setMember(customer, add.userId, add.role);
            setAdd({ userId: "", role: add.role });
            await reload();
          });
        }}
      >
        <label>
          加入成員
          <select
            name="member-user"
            value={add.userId}
            required
            onChange={(e) => setAdd({ ...add, userId: e.target.value })}
          >
            <option value="">請選擇帳號</option>
            {candidates.map((u) => (
              <option key={u.id} value={u.id}>
                {u.displayName}（{u.username}）
              </option>
            ))}
          </select>
        </label>
        <label>
          角色
          <select
            name="member-role"
            value={add.role}
            onChange={(e) => setAdd({ ...add, role: e.target.value as Role })}
          >
            {memberRoles.map((r) => (
              <option key={r} value={r}>
                {roleTerms[r]}
              </option>
            ))}
          </select>
        </label>
        <button className="outline" disabled={busy || !customer}>
          <Plus />
          加入
        </button>
      </form>
      <small className="hint">
        檢視者可檢視與匯出；編輯者另可編輯草稿與匯入；核准者另可下單凍版與上線。
      </small>
    </>
  );
}

/** Admin-only management of accounts, memberships, the resource catalog, device kinds and API tokens. */
export function AdminDialog({ me, close }: { me: User; close: () => void }) {
  const [tab, setTab] = useState<
    "users" | "members" | "resources" | "kinds" | "tokens"
  >("users");
  return (
    <Modal title="系統管理" close={close}>
      <div className="scroll admin">
        <div className="seg admin-tabs">
          <button
            className={tab === "users" ? "on" : ""}
            onClick={() => setTab("users")}
          >
            帳號
          </button>
          <button
            className={tab === "members" ? "on" : ""}
            onClick={() => setTab("members")}
          >
            客戶成員
          </button>
          <button
            className={tab === "resources" ? "on" : ""}
            onClick={() => setTab("resources")}
          >
            部署資源
          </button>
          <button
            className={tab === "kinds" ? "on" : ""}
            onClick={() => setTab("kinds")}
          >
            設備類別
          </button>
          <button
            className={tab === "tokens" ? "on" : ""}
            onClick={() => setTab("tokens")}
          >
            API 權杖
          </button>
        </div>
        {tab === "users" ? (
          <Users me={me} />
        ) : tab === "members" ? (
          <Members />
        ) : tab === "resources" ? (
          <Resources />
        ) : tab === "kinds" ? (
          <DeviceKinds />
        ) : (
          <ApiTokens />
        )}
      </div>
    </Modal>
  );
}
