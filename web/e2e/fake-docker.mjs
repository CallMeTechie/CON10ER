// A tiny stand-in for the Docker Engine API on a Unix socket, for browser tests
// that must not touch a real daemon. It knows two containers (web runs, worker
// is stopped), starts a stopped one and answers everything else with empty lists.
//
// Usage: node e2e/fake-docker.mjs <socket>; use it with CON10ER_DOCKER_HOST=unix://<socket>
import fs from 'node:fs';
import http from 'node:http';

const socket = process.argv[2];
if (!socket) throw new Error('usage: fake-docker.mjs <socket>');
fs.rmSync(socket, { force: true });

const id = (c) => c.repeat(64);
const containers = [
	{ id: id('a'), name: 'web', image: 'nginx:1.27', running: true },
	{ id: id('b'), name: 'worker', image: 'busybox:1.37', running: false }
];
const summary = (c) => ({
	Id: c.id,
	Names: [`/${c.name}`],
	Image: c.image,
	ImageID: `sha256:${id('c')}`,
	Command: 'run',
	Created: 1_760_000_000,
	Ports: [],
	Labels: {},
	State: c.running ? 'running' : 'exited',
	Status: c.running ? 'Up 2 hours' : 'Exited (1) 5 minutes ago',
	HostConfig: { NetworkMode: 'bridge' },
	NetworkSettings: { Networks: {} },
	Mounts: []
});
const inspect = (c) => ({
	Id: c.id,
	Name: `/${c.name}`,
	Created: '2026-01-01T00:00:00Z',
	Path: 'run',
	Args: [],
	Image: `sha256:${id('c')}`,
	RestartCount: 0,
	State: {
		Status: c.running ? 'running' : 'exited',
		Running: c.running,
		ExitCode: c.running ? 0 : 1,
		StartedAt: '2026-01-01T00:00:00Z',
		FinishedAt: '0001-01-01T00:00:00Z'
	},
	Config: { Image: c.image, Env: [], Cmd: ['run'], Labels: {} },
	HostConfig: { NetworkMode: 'bridge', RestartPolicy: { Name: 'no' } },
	NetworkSettings: { Networks: {} },
	Mounts: []
});

http
	.createServer((req, res) => {
		const json = (status, body) => {
			res.writeHead(status, { 'content-type': 'application/json', 'api-version': '1.51' });
			res.end(body === undefined ? undefined : JSON.stringify(body));
		};
		const path = new URL(req.url ?? '/', 'http://docker').pathname.replace(/^\/v[\d.]+/, '');
		const one = /^\/containers\/([^/]+)\/(json|start|stop|logs)$/.exec(path);
		if (one) {
			const c = containers.find((x) => x.name === one[1] || x.id.startsWith(one[1] ?? '-'));
			if (!c) return json(404, { message: `No such container: ${one[1]}` });
			if (one[2] === 'json') return json(200, inspect(c));
			if (one[2] === 'logs') return json(200);
			c.running = one[2] === 'start';
			return json(204);
		}
		switch (path) {
			case '/_ping':
				res.writeHead(200, { 'api-version': '1.51', 'content-type': 'text/plain' });
				return res.end('OK');
			case '/version':
				return json(200, { Version: '29.0.0', ApiVersion: '1.51', Os: 'linux', Arch: 'amd64' });
			case '/info':
				return json(200, { ID: 'fake', Name: 'fake', Containers: 2, OperatingSystem: 'Linux' });
			case '/containers/json':
				return json(200, containers.map(summary));
			case '/images/json':
			case '/networks':
				return json(200, []);
			case '/volumes':
				return json(200, { Volumes: [], Warnings: null });
			case '/events':
				res.writeHead(200, { 'content-type': 'application/json' });
				return res.flushHeaders();
			default:
				return json(404, { message: `not in the stand-in: ${path}` });
		}
	})
	.listen(socket, () => console.log(`fake docker on ${socket}`));
