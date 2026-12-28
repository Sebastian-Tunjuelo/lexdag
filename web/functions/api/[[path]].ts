import { proxyApiRequest, type ProxyEnv } from "../_lib/proxy";

interface PagesRequestContext {
  request: Request;
  env: ProxyEnv;
}

export function onRequest(context: PagesRequestContext): Promise<Response> {
  return proxyApiRequest(context.request, context.env);
}
