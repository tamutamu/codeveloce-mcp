package tools

import "testing"

func TestCursorOnClassOrEnumIgnoresTypePositions(t *testing.T) {
	cases := []struct {
		line   string
		column int
		want   bool
	}{
		{"export class PostgresQueryRunner", 14, true},
		{"export abstract class AbstractSqliteQueryRunner", 23, true},
		{"class PostgresQueryRunnerWrapper extends PostgresQueryRunner {", 7, true},
		{"    connectedQueryRunners: QueryRunner[] = []", 44, false},
		{"export const runners: Runner[] = []", 34, false},
		{"export function take(r: Runner) {}", 25, false},
		{"export interface Runner {", 18, false},
	}
	for _, tc := range cases {
		if got := cursorOnClassOrEnum(tc.line, tc.column); got != tc.want {
			t.Errorf("cursorOnClassOrEnum(%q, %d) = %v, want %v", tc.line, tc.column, got, tc.want)
		}
	}
}
