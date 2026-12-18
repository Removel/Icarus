// Read-only checks against real service processes. Does not invoke a model or mutate data.
const env = process.env;
async function httpCheck(name, endpoint, path, headers, valid) {
  const response = await fetch(new URL(path, endpoint), {
    headers,
    redirect: 'error',
    signal: AbortSignal.timeout(5000),
  });
  if (!response.ok) throw new Error(`${name}: HTTP ${response.status}`);
  if (!valid(await response.json())) throw new Error(`${name}: unexpected response shape`);
  return name;
}
function unifiedCheck(name, endpoint, path, valid) {
  if (!endpoint || !env.ICARUS_SERVICE_USER_KEY) throw new Error('not configured');
  return httpCheck(
    name,
    endpoint,
    path,
    { Authorization: `Bearer ${env.ICARUS_SERVICE_USER_KEY}` },
    (body) => body.code === 0 && valid(body.data),
  );
}

const checks = [
  [
    'Service Manage',
    () =>
      unifiedCheck('Service Manage', env.ICARUS_SERVICE_MANAGER_ENDPOINT, '/services', (data) =>
        Array.isArray(data?.items),
      ),
  ],
  [
    'Event',
    () =>
      unifiedCheck('Event', env.ICARUS_EVENT_ENDPOINT, '/events?page=1&page_size=1', (data) =>
        Array.isArray(data?.items),
      ),
  ],
  [
    'Memory',
    () => {
      if (!env.ICARUS_MEMORY_TARGET) throw new Error('not configured');
      return unifiedCheck(
        'Memory',
        env.ICARUS_SERVICE_MANAGER_ENDPOINT,
        `/proxy/${encodeURIComponent(env.ICARUS_MEMORY_TARGET)}/api/domain/memories?status=active&page=1&limit=1`,
        (data) => Array.isArray(data?.items),
      );
    },
  ],
  [
    'Agent',
    () => {
      if (!env.ICARUS_AGENT_TARGET) throw new Error('not configured');
      return unifiedCheck('Agent', env.ICARUS_SERVICE_MANAGER_ENDPOINT, '/services', (data) =>
        data?.items?.some(
          (service) =>
            service.service_name === env.ICARUS_AGENT_TARGET &&
            service.enabled &&
            service.online &&
            service.allow_user_control,
        ),
      );
    },
  ],
];
const results = await Promise.allSettled(checks.map(async ([, check]) => check()));
for (const [index, result] of results.entries()) {
  if (result.status === 'fulfilled') console.log(`${checks[index][0]}: ready`);
  else {
    // Deliberately omit URLs, credentials, response bodies and nested error causes.
    console.error(
      `${checks[index][0]}: unavailable (${result.reason instanceof Error ? result.reason.message : 'request failed'})`,
    );
    process.exitCode = 1;
  }
}
