//go:build browser

package crypto_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"amadan.net/rastrillo/rastrillo/harness"
)

// twinTimes is what one page load measured, in milliseconds.
type twinTimes struct {
	Using     map[string]string `json:"using"`
	FirstSeal float64           `json:"firstSeal"`
	FirstSign float64           `json:"firstSign"`
	Seal      [2]float64        `json:"seal"`
	Open      [2]float64        `json:"open"`
	Sign      [2]float64        `json:"sign"`
	Verify    [2]float64        `json:"verify"`
}

// measureTwin times the twin from a page that has loaded none of it.
// firstSeal is everything a first seal waits for: the four files, the
// admission of the KEM, a key loaded from its seed and the seal.
// firstSign is the same for the signer, with the files already there.
// The rest are the median and the 95th percentile of forty calls with
// keys already loaded.
const measureTwin = `(async () => {
	const native = %t;
	const started = performance.now();
	const { selectBackends } = await import("/crypto/pq.mjs");
	const { withBackends } = await import("/crypto/crypto-v2.mjs");
	const pq = selectBackends({ native });
	const api = withBackends(pq);
	const context = "example/grant/v2";
	const message = new Uint8Array(32).fill(7);
	const box = await api.boxKeyFromSeed(new Uint8Array(32).fill(1));
	let sealed = await api.sealV2(box.pub, context, null, message);
	const firstSeal = performance.now() - started;
	const signer = await api.signKeyFromSeed(new Uint8Array(32).fill(2));
	let signature = await api.signV2(signer, context, message);
	const firstSign = performance.now() - started - firstSeal;
	const times = { seal: [], open: [], sign: [], verify: [] };
	const timed = async (name, call) => {
		const before = performance.now();
		const result = await call();
		times[name].push(performance.now() - before);
		return result;
	};
	for (let i = 0; i < 40; i++) {
		sealed = await timed("seal",
			() => api.sealV2(box.pub, context, null, message));
		await timed("open", () => api.openV2(box, context, null, sealed));
		signature = await timed("sign",
			() => api.signV2(signer, context, message));
		await timed("verify",
			() => api.verifyV2(signer.pub, context, message, signature));
	}
	const spread = (samples) => {
		samples.sort((a, b) => a - b);
		return [samples[20], samples[38]];
	};
	return {
		using: await pq.report(), firstSeal, firstSign,
		seal: spread(times.seal), open: spread(times.open),
		sign: spread(times.sign), verify: spread(times.verify),
	};
})()`

// TestMeasureJSTwinV2 times sealing, opening, signing and verifying in
// Chromium with the CPU throttled, for the budget in the spec's
// section 9: on a mid-range phone on the fallback path, seal and open
// under 10 ms, sign under 50 ms, verify under 15 ms, and a first load
// of the fallback under 300 ms. A throttled laptop stands in for the
// phone, as it does in pow's measurement, so this reports and does not
// assert. Opt-in: it is a measurement, and wants a quiet machine.
//
//	CRYPTO_V2_MEASURE=1 go test -tags browser -run Measure -v ./crypto/
func TestMeasureJSTwinV2(t *testing.T) {
	if os.Getenv("CRYPTO_V2_MEASURE") == "" {
		t.Skip("set CRYPTO_V2_MEASURE=1 to measure")
	}
	rig := twinRig(t)
	rig.Run(chromedp.Func(
		func(ctx context.Context, target *chromedp.Target) error {
			_, err := cdp.Call(ctx, target, network.SetCacheDisabled,
				network.SetCacheDisabledParams{CacheDisabled: true})
			return err
		}))
	for _, native := range []bool{false, true} {
		for _, rate := range []float64{1, 4, 6} {
			rig.Run(chromedp.Func(
				func(ctx context.Context, target *chromedp.Target) error {
					_, err := cdp.Call(ctx, target,
						emulation.SetCPUThrottlingRate,
						emulation.SetCPUThrottlingRateParams{Rate: rate})
					return err
				}),
				// A new page, so that no module is loaded and no
				// backend chosen yet.
				chromedp.Navigate(rig.Origin+"/"))
			times := harness.Evaluate[twinTimes](rig,
				fmt.Sprintf(measureTwin, native), chromedp.EvalAwaitPromise)
			path := "the fallback alone"
			if native {
				path = fmt.Sprintf("native where it is (ML-KEM %s, ML-DSA "+
					"%s)", times.Using["mlkem"], times.Using["mldsa"])
			}
			t.Logf("throttle %gx, %s: first seal %.0f ms, first sign "+
				"%.0f ms; median and p95 in ms: seal %.1f %.1f, open "+
				"%.1f %.1f, sign %.1f %.1f, verify %.1f %.1f", rate, path,
				times.FirstSeal, times.FirstSign, times.Seal[0],
				times.Seal[1], times.Open[0], times.Open[1], times.Sign[0],
				times.Sign[1], times.Verify[0], times.Verify[1])
		}
	}
}
