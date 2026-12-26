export type Spec = {
  name: string;
  memory_mib: number;
  network: boolean;
  autostart: boolean;
};
export type Box = Spec & { id: string; running: boolean; started_at?: string };
export type Fleet = {
  instances: Box[];
  budget_mib: number;
  lazycat: boolean;
  exchange: boolean;
};
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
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
  const response = await fetch("/api/v1/" + path, {
    method,
    redirect: "error",
    headers: {
      ...(key ? { Authorization: `Bearer ${key}` } : {}),
      ...(body ? { "Content-Type": "application/json" } : {}),
    },
    body: body ? JSON.stringify(body) : undefined,
    signal: AbortSignal.timeout(45000),
  });
  if (!response.ok) {
    const data = await response.json().catch(() => null);
    throw new ApiError(
      response.status,
      data?.error || `请求失败 (${response.status})`,
    );
  }
  return response.status === 204 ? (undefined as T) : response.json();
}
