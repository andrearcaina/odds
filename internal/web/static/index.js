window.oddsApp = function () {
    return {
        loading: false,
        clockTimer: null,
        stream: null,
        now: Date.now(),
        data: { games: [], stale: true, error: "" },

        init() {
            this.loading = true;
            const stream = new EventSource("/api/odds/stream");
            this.stream = stream;
            stream.onmessage = (event) => {
                this.data = JSON.parse(event.data);
                this.loading = false;
            };
            stream.onerror = () => {
                this.loading = false;
                this.data = {
                    ...this.data,
                    live: false,
                    stale: true,
                    error: "Reconnecting to the app",
                };
            };
            this.clockTimer = setInterval(() => (this.now = Date.now()), 1000);
        },

        destroy() {
            this.stream?.close();
            clearInterval(this.clockTimer);
        },

        formatTime(value) {
            return value
                ? new Date(value).toLocaleString("en-CA", {
                      timeZone: "America/Toronto",
                      weekday: "short",
                      month: "short",
                      day: "numeric",
                      hour: "numeric",
                      minute: "2-digit",
                      second: "2-digit",
                      timeZoneName: "short",
                  })
                : "";
        },

        hasSnapshot() {
            if (!this.data.fetchedAt) return false;

            const timestamp = new Date(this.data.fetchedAt).getTime();
            return Number.isFinite(timestamp) && timestamp > 0;
        },

        signed(value) {
            return value == null ? "" : (value > 0 ? "+" : "") + value;
        },

        previousPrice(price, market = "") {
            if (!price.previousOdds) return "";

            if (price.previousLine == null) {
                return `was ${price.previousOdds}`;
            }

            if (market === "total") {
                return `was ${this.totalLabel(price.label)} ${Math.abs(price.previousLine)} ${price.previousOdds}`;
            }

            return `was ${price.previousOdds} ${this.signed(price.previousLine)}`;
        },

        totalLabel(label) {
            return label === "Over" ? "O" : label === "Under" ? "U" : label;
        },

        isStale() {
            if (this.data.stale || !this.hasSnapshot()) return true;
            if (this.data.live) return false;

            const interval = Number(document.body.dataset.refreshIntervalMs);
            const age = this.now - new Date(this.data.fetchedAt).getTime();
            return age > interval * 2;
        },

        snapshotAge() {
            if (!this.hasSnapshot()) return "";

            const age = Math.max(
                0,
                Math.floor(
                    (this.now - new Date(this.data.fetchedAt).getTime()) / 1000,
                ),
            );
            return `${age}s old`;
        },
    };
};
