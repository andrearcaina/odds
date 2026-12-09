import { createServer, type IncomingMessage, type ServerResponse } from "node:http";

const snapshotURL = process.env.DRAFTKINGS_URL;
const socketURL = process.env.DRAFTKINGS_UPSTREAM_WS_URL ??
    "wss://sportsbook-ws-ca-on.draftkings.com/websocket?format=json&locale=en-US";
const host = process.env.SIDECAR_HOST ?? "127.0.0.1";
const port = Number(process.env.SIDECAR_PORT ?? "8081");
const timeout = Number(process.env.HTTP_TIMEOUT ?? "10") * 1000;
const maxFrameSize = 2 * 1024 * 1024;

if (!snapshotURL) throw new Error("DRAFTKINGS_URL is required");

type Subscription = {
    entity: string;
    query: string;
    includeMarkets: string;
    locale?: string;
};

async function snapshot(url: string, res: ServerResponse) {
    const disconnect = new AbortController();
    res.once("close", () => disconnect.abort());
    try {
        const response = await fetch(url, {
            headers: { Accept: "application/json" },
            signal: AbortSignal.any([AbortSignal.timeout(timeout), disconnect.signal]),
        });
        if (!response.ok) {
            await response.body?.cancel();
            res.writeHead(response.status).end();
            return;
        }
        const body = Buffer.from(await response.arrayBuffer());
        res.writeHead(response.status, {
            "Content-Type": response.headers.get("content-type") ?? "application/json",
        }).end(body);
    } catch (error) {
        if (!disconnect.signal.aborted) {
            console.warn("DraftKings snapshot request failed", error);
            res.writeHead(502).end();
        }
    }
}

let streaming = false;

async function stream(req: IncomingMessage, res: ServerResponse) {
    if (streaming) {
        res.writeHead(503).end();
        return;
    }

    streaming = true;
    let upstream: WebSocket;
    try {
        let body = "";
        for await (const chunk of req) {
            body += chunk.toString();
            if (body.length > 8192) {
                res.writeHead(413).end();
                streaming = false;
                return;
            }
        }
        const sub: Subscription = JSON.parse(body);
        if (sub.entity !== "events" || !sub.query?.includes("88808") ||
            !sub.includeMarkets?.includes("4518")) {
            res.writeHead(400).end();
            streaming = false;
            return;
        }

        const id = "league-88808-4518";
        upstream = new WebSocket(socketURL);
        const ackTimeout = setTimeout(() => fail("DraftKings WebSocket subscription timed out"), 5000);

        function close() {
            clearTimeout(ackTimeout);
            streaming = false;
            if (upstream.readyState < WebSocket.CLOSING) upstream.close();
        }

        function fail(message: string) {
            if (res.destroyed || res.writableEnded) return;
            console.warn(message);
            if (res.headersSent) res.destroy();
            else res.writeHead(502).end();
        }

        res.once("close", close);
        upstream.addEventListener("open", () => {
            upstream.send(JSON.stringify({
                jsonrpc: "2.0",
                method: "subscribe",
                id,
                params: {
                    entity: sub.entity,
                    queryParams: {
                        query: sub.query,
                        includeMarkets: sub.includeMarkets,
                        initialData: false,
                        projection: "sportsbook",
                        locale: sub.locale || "en",
                    },
                    forwardedHeaders: {},
                    clientMetadata: {
                        feature: "league",
                        "X-Client-Name": "web",
                        "X-Client-Version": "unknown",
                    },
                    jwt: "",
                    siteName: "dkcaon",
                },
            }));
        });
        upstream.addEventListener("message", (event) => {
            if (typeof event.data !== "string" || Buffer.byteLength(event.data) > maxFrameSize) {
                fail("Invalid DraftKings WebSocket frame");
                return;
            }

            try {
                const frame = JSON.parse(event.data);
                if (frame.error || frame.event === "unsubscribed") {
                    fail("DraftKings rejected or ended the NFL subscription");
                    return;
                }
                if (frame.id !== id) return;
                if (frame.event === "subscribed" && !res.headersSent) {
                    clearTimeout(ackTimeout);
                    res.writeHead(200, { "Content-Type": "application/x-ndjson" });
                    res.flushHeaders();
                }
                if (frame.event === "update" && res.headersSent) {
                    if (!frame.data?.data || typeof frame.data.data !== "object") {
                        fail("Invalid DraftKings update");
                    } else if (!res.write(JSON.stringify(frame.data.data) + "\n") &&
                        res.writableLength > maxFrameSize) {
                        fail("Odds is falling behind the WebSocket relay");
                    }
                }
            } catch {
                fail("DraftKings sent invalid WebSocket JSON");
            }
        });
        upstream.addEventListener("error", () => fail("DraftKings WebSocket connection failed"));
        upstream.addEventListener("close", () => fail("DraftKings WebSocket closed"));
    } catch {
        streaming = false;
        if (!res.destroyed) res.writeHead(400).end();
    }
}

const server = createServer(async (req, res) => {
    if (req.method === "GET" && req.url === "/healthz") {
        res.writeHead(200).end("ok\n");
    } else if (req.method === "GET" && req.url === "/snapshot") {
        await snapshot(snapshotURL, res);
    } else if (req.method === "POST" && req.url === "/stream") {
        await stream(req, res);
    } else {
        res.writeHead(404).end();
    }
});

server.listen(port, host, () => {
    console.log(`Odds sidecar listening on ${host}:${port}`);
});
