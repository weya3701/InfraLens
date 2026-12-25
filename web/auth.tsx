import { useState } from "react";
import { KeyRound, Layers, LogIn } from "lucide-react";
import { Modal } from "./editor";
import { db, type User } from "./db";

function LoginForm({
  onLogin,
  submit = "登入",
}: {
  onLogin: (u: User) => void;
  submit?: string;
}) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, fail] = useState("");
  const [busy, wait] = useState(false);
  return (
    <form
      className="login-form"
      onSubmit={async (e) => {
        e.preventDefault();
        wait(true);
        fail("");
        try {
          onLogin(await db.login(username, password));
        } catch (err) {
          fail(err instanceof Error ? err.message : String(err));
          setPassword("");
        } finally {
          wait(false);
        }
      }}
    >
      <label>
        帳號
        <input
          name="username"
          autoComplete="username"
          value={username}
          onChange={(e) => setUsername(e.target.value)}
          required
          autoFocus
        />
      </label>
      <label>
        密碼
        <input
          name="password"
          type="password"
          autoComplete="current-password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          required
        />
      </label>
      {error && (
        <p role="alert" className="db-error">
          {error}
        </p>
      )}
      <button className="primary" disabled={busy}>
        <LogIn />
        {submit}
      </button>
    </form>
  );
}

/** Full-page sign-in shown before the editor in database mode. */
export function LoginScreen({ onLogin }: { onLogin: (u: User) => void }) {
  return (
    <main className="login">
      <div className="login-card">
        <div className="brand">
          <Layers />
          InfraLens
        </div>
        <p>請以帳號密碼登入。帳號由系統管理員建立。</p>
        <LoginForm onLogin={onLogin} />
      </div>
    </main>
  );
}

/** Sign in again after the session expired; the page keeps unsaved work. */
export function ReloginDialog({
  user,
  onLogin,
}: {
  user: User;
  onLogin: (u: User) => void;
}) {
  return (
    <Modal title="登入已逾時" close={() => {}}>
      <div className="scroll">
        <p>
          工作階段已結束，畫面上的修改仍保留。請重新登入後再試一次。
          {user && "（原登入帳號：" + user.username + "）"}
        </p>
        <LoginForm onLogin={onLogin} submit="重新登入" />
      </div>
    </Modal>
  );
}

export function PasswordDialog({ close }: { close: () => void }) {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [again, setAgain] = useState("");
  const [error, fail] = useState("");
  const [done, finish] = useState(false);
  const [busy, wait] = useState(false);
  return (
    <Modal title="變更密碼" close={close}>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          if (next !== again) return fail("兩次輸入的新密碼不同");
          wait(true);
          fail("");
          try {
            await db.changePassword(current, next);
            finish(true);
          } catch (err) {
            fail(err instanceof Error ? err.message : String(err));
          } finally {
            wait(false);
          }
        }}
      >
        <div className="scroll">
          {done ? (
            <p>密碼已變更，其他裝置上的登入已登出。</p>
          ) : (
            <>
              <label>
                目前密碼
                <input
                  name="current"
                  type="password"
                  autoComplete="current-password"
                  value={current}
                  onChange={(e) => setCurrent(e.target.value)}
                  required
                />
              </label>
              <label>
                新密碼（至少 10 個字元）
                <input
                  name="next"
                  type="password"
                  autoComplete="new-password"
                  minLength={10}
                  value={next}
                  onChange={(e) => setNext(e.target.value)}
                  required
                />
              </label>
              <label>
                再輸入一次新密碼
                <input
                  name="again"
                  type="password"
                  autoComplete="new-password"
                  value={again}
                  onChange={(e) => setAgain(e.target.value)}
                  required
                />
              </label>
              {error && (
                <p role="alert" className="db-error">
                  {error}
                </p>
              )}
            </>
          )}
        </div>
        <footer>
          {done ? (
            <button type="button" className="primary" onClick={close}>
              完成
            </button>
          ) : (
            <>
              <button type="button" onClick={close}>
                取消
              </button>
              <button className="primary" disabled={busy}>
                <KeyRound />
                變更密碼
              </button>
            </>
          )}
        </footer>
      </form>
    </Modal>
  );
}
