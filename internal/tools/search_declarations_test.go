package tools

import "testing"

func TestReexportLine(t *testing.T) {
	for line, want := range map[string]bool{
		"export { createBunWebSocket, upgradeWebSocket, websocket } from './websocket'": true,
		"import { upgradeWebSocket } from './websocket'":                                true,
		"export type { UpgradeWebSocket } from './types'":                               true,
		"export * from './x'": true,
		"export const upgradeWebSocket: UpgradeWebSocket<any> = defineWebSocketHelper(": false,
		"  upgradeWebSocket: UpgradeWebSocket<T>":                                       false,
		"export function upgradeWebSocket(":                                             false,
	} {
		if got := reexportLine.MatchString(line); got != want {
			t.Errorf("%q: got %v, want %v", line, got, want)
		}
	}
}
