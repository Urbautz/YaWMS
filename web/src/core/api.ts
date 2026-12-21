// Calls to the server's interim JSON API (until GraphQL exists) and sign out.

/** An answer from the API: the status and, if there is one, the JSON body. */
export interface ApiResult<T> {
  status: number;
  ok: boolean;
  body: T | undefined;
}

/** Error body of the API: {"error": code, ...details}. */
export interface ApiError {
  error: string;
  [detail: string]: unknown;
}

/**
 * Sends a request with an optional JSON body. Throws only if the server
 * cannot be reached, or if signal aborts it (an AbortError).
 */
export async function api<T>(method: "GET" | "POST", url: string, body?: unknown, signal?: AbortSignal): Promise<ApiResult<T>> {
  const init: RequestInit = {
    method,
    headers: { Accept: "application/json" },
    credentials: "same-origin",
    cache: "no-store",
  };
  if (signal) init.signal = signal;
  if (body !== undefined) {
    init.headers = { ...init.headers, "Content-Type": "application/json" };
    init.body = JSON.stringify(body);
  }
  const res = await fetch(url, init);
  let parsed: T | undefined;
  if (res.headers.get("Content-Type")?.startsWith("application/json")) {
    parsed = (await res.json()) as T;
  }
  return { status: res.status, ok: res.ok, body: parsed };
}

/** The error code of a failed answer, "" if it has none. */
export function errorCode(res: ApiResult<unknown>): string {
  const b = res.body as Partial<ApiError> | undefined;
  return typeof b?.error === "string" ? b.error : "";
}

/**
 * Makes button sign the user out: POST /logout, then reload, which shows the
 * login page. onError gets a message if the server cannot be reached.
 */
export function wireSignOut(button: HTMLButtonElement, onError: (message: string) => void): void {
  button.addEventListener("click", async () => {
    button.disabled = true;
    button.setAttribute("aria-busy", "true");
    try {
      // Any answer means the session is over or was already gone.
      await api("POST", "/logout", {});
    } catch {
      button.disabled = false;
      button.setAttribute("aria-busy", "false");
      onError(signOutMessages.network);
      return;
    }
    location.assign("/");
  });
}

const signOutMessages = {
  network: "Cannot reach the server. Check your connection and try again.",
} as const;
