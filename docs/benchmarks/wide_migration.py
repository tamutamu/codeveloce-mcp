"""Static, multi-file API migration with package aliases and local shadowing."""

import subprocess

PROMPT = """The billing package has shipped InvoiceTotal. Switch all consumers of billing.Total in this Go module to the new API, including function values. Preserve both declarations, all unrelated behavior, strings and comments. Verify the migration and run the tests. Do not commit. Summarize briefly."""
CHANNELS = [
    "checkout",
    "cart",
    "refund",
    "settlement",
    "report",
    "tax",
    "order",
    "quote",
    "receipt",
    "export",
    "importjob",
    "payout",
    "invoice",
    "credit",
    "debit",
    "shipping",
    "discount",
    "subscription",
]


def fixture(migrated=False):
    files = {
        "go.mod": "module example.org/shop\n\ngo 1.23\n",
        "billing/total.go": """package billing

func Total(mills int) int        { return mills / 10 }
func InvoiceTotal(mills int) int { return (mills + 5) / 10 }
""",
        "inventory/total.go": "package inventory\n\nfunc Total(items int) int { return items }\n",
        "stock.go": "package shop\n\ntype Stock struct{}\n\nfunc (Stock) Total(n int) int { return n * 2 }\n",
        "stock_test.go": """package shop

import "testing"

func TestStock(t *testing.T) {
	if (Stock{}).Total(4) != 8 {
		t.Fatal("stock")
	}
}
""",
    }
    target = "InvoiceTotal" if migrated else "Total"
    for i, channel in enumerate(CHANNELS):
        alias = ["fees", "ledger", "billing", "cost", "price", "rates"][i % 6]
        name = channel.title()
        expression = (
            f"{alias}.{target}(n)" if i % 3 else f"funcCall({alias}.{target}, n)"
        )
        files[channel + ".go"] = f'''package shop

import (
	{alias} "example.org/shop/billing"
	"example.org/shop/inventory"
)

// {name} keeps the legacy metric label "{alias}.Total".
func {name}(n int) int {{
	return {expression}
}}

func {name}Stock(n int) int {{
	{alias} := Stock{{}}
	return {alias}.Total(n) + inventory.Total(n)
}}
'''
    files["apply.go"] = (
        "package shop\n\nfunc funcCall(f func(int) int, n int) int { return f(n) }\n"
    )
    return files


def grade(root):
    expected = fixture(True)
    if any(p.is_symlink() for p in root.rglob("*")) or {
        p.relative_to(root).as_posix() for p in root.rglob("*") if p.is_file()
    } != set(expected):
        return False

    def formatted(code):
        return subprocess.run(
            ["gofmt"], input=code, text=True, capture_output=True, check=True
        ).stdout

    try:
        if (
            any(
                formatted((root / path).read_text()) != formatted(body)
                for path, body in expected.items()
                if path.endswith(".go")
            )
            or (root / "go.mod").read_text() != expected["go.mod"]
        ):
            return False
    except subprocess.CalledProcessError:
        return False
    checks = "".join(
        f'if {c.title()}(n)!=(n+5)/10 || {c.title()}Stock(n)!=3*n {{t.Fatal("{c}")}}\n'
        for c in CHANNELS
    )
    (root / "hidden_test.go").write_text(
        'package shop\nimport "testing"\nfunc TestAll(t *testing.T){for _,n:=range []int{1,4,5,6,14,15,16,1999}{\n'
        + checks
        + "}}\n"
    )
    return (
        subprocess.run(
            ["go", "test", "-count=1", "./..."],
            cwd=root,
            capture_output=True,
            timeout=30,
            check=False,
        ).returncode
        == 0
    )
