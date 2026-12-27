export type Defaults = {
  image: string;
  disable_exchange: boolean;
  memory_mib: number;
  network: boolean;
  autostart: boolean;
};
export type Box = Defaults & {
  username: string;
  has_password: boolean;
  architecture?: "arm64" | "amd64";
  name: string;
  revision: number;
  id: string;
  running: boolean;
  started_at?: string;
};
export type Fleet = {
  instances: Box[];
  images: string[];
  image_info: Record<
    string,
    { platform: string; reference?: string; digest?: string; builtin?: boolean }
  >;
  settings: Defaults & {
    budget_mib: number;
    revision: number;
    hub_mirror: string;
  };
  budget_mib: number;
  lazycat: boolean;
  exchange: boolean;
};
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly gateway = false,
  ) {
    super(message);
  }
}
export async function request<T>(
  path: string,
  method = "GET",
  body?: unknown,
  key?: string,
): Promise<T> {
  const upload = body instanceof File;
  const response = await fetch("/api/v1/" + path, {
    method,
    redirect: "error",
    headers: {
      ...(key ? { Authorization: `Bearer ${key}` } : {}),
      ...(body
        ? { "Content-Type": upload ? "application/x-tar" : "application/json" }
        : {}),
    },
    body: upload ? body : body ? JSON.stringify(body) : undefined,
    signal: AbortSignal.timeout(upload ? 660000 : 45000),
  });
  if (!response.ok) {
    const data = await response.json().catch(() => null);
    throw new ApiError(
      response.status,
      data?.error || `请求失败 (${response.status})`,
      response.headers.get("X-TinyBox-Login") === "gateway",
    );
  }
  return response.status === 204 ? (undefined as T) : response.json();
}
