package app

import (
	"encoding/json"
	"os"
	"testing"
)

func TestNaiveH3UDPProbeDoesNotCrash(t *testing.T) {
	configPath := os.Getenv("HALO_NAIVE_H3_CONFIG")
	if configPath == "" {
		t.Skip("HALO_NAIVE_H3_CONFIG 未指定 Naive H3 配置")
	}
	document, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("无法读取 Naive H3 配置样本: %v", err)
	}
	var cfg struct {
		Outbounds []struct {
			Type string
			Quic bool
		}
	}
	if err := json.Unmarshal(document, &cfg); err != nil || len(cfg.Outbounds) == 0 ||
		cfg.Outbounds[0].Type != "naive" || !cfg.Outbounds[0].Quic {
		t.Fatal("Naive H3 检测需要首个出站为启用 QUIC 的 Naive 节点")
	}

	a := newTestApp(t)
	// 与 UI 的 metric=udp 调用保持一致：带 configs，因此逐个节点跑真实内核。
	results := a.runProbes(speedParams{
		TaskID:    "e2e-udp-h3",
		Metric:    metricUDP,
		Configs:   []string{string(document)},
		Endpoints: []string{""},
		NodeIDs:   []string{"naive-h3"},
	}, make(chan struct{}))

	if len(results) != 1 {
		t.Fatalf("结果数 = %d, 期望 1", len(results))
	}
	got := results[0]
	t.Logf("结果: ok=%v metric=%s code=%q msg=%q latency=%dms",
		got.Ok, got.Metric, got.ErrorCode, got.ErrorMsg, got.LatencyMs)

	if !got.Ok || got.NodeID != "naive-h3" || got.Metric != metricUDP {
		t.Fatalf("Naive H3 探测失败，错误码 %q", got.ErrorCode)
	}
}
