import { StrictMode, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Button, Result, Spin } from "antd";
import "@fontsource/jetbrains-mono/400.css";
import "@fontsource/jetbrains-mono/600.css";
import "./styles.css";
import { App } from "./App";
import { ThemeRoot } from "./theme";
import { handleSignedOut, setProject, team, type AuthConfig, type Me } from "./api";
import { setStorageScope } from "./store";
import { lastProject, projectFromURL, useTeam } from "./team";
import { fromPath, toPath } from "./routes";
import { AuthPage } from "./components/AuthPage";
import { InvitePage } from "./components/InvitePage";
import { ResetPage } from "./components/ResetPage";
import { NoProjectsPage } from "./components/NoProjectsPage";

const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: false } },
});

/** Picks the project to open: the one in the URL, else the last one used. */
function chooseProject(me: Me): string | null {
  const all = me.workspaces.flatMap((w) => w.projects.map((p) => p.id));
  for (const id of [projectFromURL(), lastProject()]) if (id && all.includes(id)) return id;
  return all[0] ?? null;
}

type Boot =
  | { state: "loading" }
  | { state: "signin"; config: AuthConfig }
  | { state: "ready" }
  | { state: "noProjects"; me: Me }
  | { state: "noAccess" }
  | { state: "error"; message: string };

// A team server needs a signed-in user and an open project before the app
// renders; local Pyro renders straight away.
function TeamRoot({ config }: { config: AuthConfig }) {
  const [boot, setBoot] = useState<Boot>({ state: "loading" });
  const setTeam = useTeam((s) => s.set);

  useEffect(() => {
    handleSignedOut(() => setBoot({ state: "signin", config }));
    (async () => {
      if (!config.signedIn) {
        setBoot({ state: "signin", config });
        return;
      }
      try {
        const me = await team.me();
        const linked = projectFromURL();
        if (linked && !me.workspaces.some((w) => w.projects.some((p) => p.id === linked))) {
          setBoot({ state: "noAccess" });
          return;
        }
        const id = chooseProject(me);
        if (!id) {
          setBoot({ state: "noProjects", me });
          return;
        }
        // Keep a link to a page in this project or to a team page (/admin);
        // put a project page without its project (/reports) into this one.
        // App opens the page.
        const addr = fromPath(window.location.pathname);
        if (addr.known && addr.project !== id) {
          const page = addr.selected !== null ? toPath(addr.selected, id) : null;
          const teamPage = page !== null && !page.startsWith("/p/");
          if (!teamPage) window.history.replaceState(null, "", page ?? `/p/${encodeURIComponent(id)}`);
        }
        try {
          localStorage.setItem("pyro.project", id);
        } catch {
          /* storage unavailable */
        }
        setProject(id);
        setStorageScope(id);
        setTeam({ me, project: await team.project(id) });
        setBoot({ state: "ready" });
      } catch (e) {
        if ((e as { status?: number }).status === 401) setBoot({ state: "signin", config });
        else setBoot({ state: "error", message: (e as Error).message });
      }
    })();
  }, [config, setTeam]);

  switch (boot.state) {
    case "loading":
      return <Spin fullscreen />;
    case "signin":
      // A full load after sign-in starts every query (and the event socket) clean.
      return <AuthPage config={boot.config} onSignedIn={() => window.location.reload()} />;
    case "noProjects":
      return <NoProjectsPage me={boot.me} />;
    case "noAccess":
      return (
        <Result
          status="403"
          title="This project doesn't exist, or you aren't a member"
          subTitle="If someone shared this link with you, ask them to invite you to the project."
          extra={
            <Button type="primary" onClick={() => window.location.assign("/")}>
              Open my projects
            </Button>
          }
        />
      );
    case "error":
      return <Result status="warning" title="Can't open Pyro" subTitle={boot.message} />;
    default:
      return <App />;
  }
}

function render(config: AuthConfig | null) {
  const invite = config && /^\/invite\/([^/]+)/.exec(window.location.pathname);
  const reset = config && /^\/reset\/([^/]+)/.exec(window.location.pathname);
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <QueryClientProvider client={queryClient}>
        <ThemeRoot>
          {reset ? (
            <ResetPage token={decodeURIComponent(reset[1])} />
          ) : invite ? (
            <InvitePage token={decodeURIComponent(invite[1])} config={config!} />
          ) : config ? (
            <TeamRoot config={config} />
          ) : (
            <App />
          )}
        </ThemeRoot>
      </QueryClientProvider>
    </StrictMode>,
  );
}

team.config().then(render);
