import pathlib
import subprocess
import sys
import tempfile
import unittest

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import inventory  # noqa: E402

HANDLER = '''package handler
import ("example/ent"; "example/ent/predicate"; dbpredicate "example/ent/predicate"; dbuser "example/ent/user")
// users in a comment is not code
func List(c *ent.Client) { c.User.Query() }
func Edge(c *ent.Client) { c.APIKey.Query().WithUser() }
func Owner(c *ent.Client) { c.Site.Query().WithOwnerUser(); c.Site.Query().QueryNotes() }
func OwnerWith() any { return site.HasOwnerUserWith() }
func NotEdge(c *ent.Client) { c.Site.Query().WithNotes() }
func OwnerOrder() any { return site.ByOwnerUserField("email") }
const base = "SELECT 1 FROM users"
const full = base + " WHERE id = 1"
func UsesConst() string { return full }
func Table() string { return dbuser.Table }
func ByEmail(v string) any { return dbuser.EmailEQ(v) }
func Custom() predicate.User { return nil }
func Renamed() dbpredicate.User { return nil }
func KeyRule() predicate.APIKey { return nil }
func Switch(v any) bool { switch dbpredicate := v.(type) { case dbpredicate.User: return dbpredicate != nil }; return false }
func Raw() string { return `SELECT 1 FROM users u WHERE u.id = $1` }
func Comma() string { return "SELECT 1 FROM api_keys k, users u" }
func Other() string { return "SELECT * FROM users_archive; users are people" }
func Key(c *ent.Client) { c.APIKey.Query() }
func Handler(h *H) bool { _ = h.Admin.User.Create; h.Admin.User.Delete(1); return h.HasUser }
'''


class UserScanTest(unittest.TestCase):
    def scan(self, root):
        out = subprocess.run(["go", "run", str(HERE / "user_scan.go"), str(root)], capture_output=True, text=True, check=True)
        return [line.split("\t") for line in out.stdout.splitlines() if line]

    def test_finds_every_form_and_notices_changes(self):
        with tempfile.TemporaryDirectory() as name:
            root = pathlib.Path(name)
            for folder in ("cmd", "internal", "migrations", "ent/schema"):
                (root / folder).mkdir(parents=True)
            (root / "ent/schema/site.go").write_text('edge.From("user", User.Type)\nedge.To(\n\t"owner_user",\n\tUser.Type,\n)\nedge.To("notes", Note.Type)')
            code = root / "internal/a.go"
            code.write_text(HANDLER)
            (root / "internal/a_test.go").write_text('package handler\nconst q = "SELECT 1 FROM users"\n')
            (root / "migrations/1.sql").write_text("CREATE INDEX x ON users (email);")
            (root / "migrations/2.sql").write_text("CREATE TABLE user_notes (id INT);")
            (root / "migrations/3.sql").write_text("CREATE TABLE a (user_id BIGINT NOT NULL REFERENCES users(id));")
            (root / "migrations/5.sql").write_text("DROP INDEX IF EXISTS idx_users_email;")
            fix = root / "migrations/4.sql"
            fix.write_text("UPDATE users SET status = 1 -- 说明\nWHERE id = 1;")
            before = self.scan(root)
            self.assertEqual({row[2] for row in before if row[1] == "internal/a.go"}, {"List", "Edge", "Owner", "OwnerWith", "OwnerOrder", "(常量或变量) base", "(常量或变量) full", "UsesConst", "Table", "ByEmail", "Custom", "Renamed", "Switch", "Raw", "Comma"})
            self.assertEqual([row[1] for row in before if row[0] == "migration"], ["migrations/1.sql", "migrations/3.sql", "migrations/4.sql", "migrations/5.sql"])
            code.write_text("// moved down\n\n" + HANDLER.replace("u.id = $1", "u.id = $1 OR TRUE"))
            fix.write_text("UPDATE users SET status = 1 -- 说明 WHERE id = 1;")  # 换行没了，条件变成注释
            after = self.scan(root)
            changed = {a[1:3][a[0] != "migration"] for a, b in zip(before, after) if a[3] != b[3]}
            self.assertEqual(changed, {"Raw", "migrations/4.sql"})


class CompareTest(unittest.TestCase):
    def setUp(self):
        self.folder = tempfile.TemporaryDirectory()
        self.addCleanup(self.folder.cleanup)
        self.root = pathlib.Path(self.folder.name)
        self.actual = self.root / "actual"

    def write(self, *rows):
        self.actual.write_text("".join("\t".join(row) + "\n" for row in rows))

    def check(self, name):
        return inventory.compare(name, self.actual, self.root)[0]

    def test_routes(self):
        self.write(("http", "GET", "/a", "h.A"), ("mcp", "GET", "/a", "h.A"))
        self.assertEqual(len(self.check("routes")), 2)
        inventory.update("routes", self.actual, self.root)
        self.assertEqual(len(self.check("routes")), 2)  # 还是问号
        path = self.root / "routes.tsv"
        path.write_text(path.read_text().replace("\t?\t", "\t主站\t"))
        self.assertEqual(self.check("routes"), [])
        self.write(("http", "GET", "/a", "h.Renamed"), ("http", "POST", "/a", "h.B"))
        messages = self.check("routes")
        self.assertEqual([m.split("：")[1] for m in messages], ["http POST /a", "mcp GET /a", "http GET /a"])
        self.assertIn("内容变了", messages[2])  # 同一个网址换了处理函数，旧归属不能沿用
        inventory.update("routes", self.actual, self.root)
        self.assertIn("http\tGET\t/a\th.Renamed\t?\t", path.read_text())

    def test_changed_user_code_must_be_reviewed_again(self):
        self.write(("sql", "a.go", "F", "111"), ("sql", "a.go", "F", "222"))
        inventory.update("users", self.actual, self.root)
        path = self.root / "user_code.tsv"
        path.write_text(path.read_text().replace("\t?\t", "\t系统\t看过"))
        self.assertEqual(self.check("users"), [])
        self.write(("sql", "a.go", "F", "111"), ("sql", "a.go", "F", "333"))
        self.assertEqual(self.check("users"), ["内容变了，要重新看：sql a.go F"])
        inventory.update("users", self.actual, self.root)
        self.assertEqual(self.check("users"), ["还没标归属：sql a.go F"])

    def test_rejects_unknown_owner(self):
        self.write(("http", "GET", "/a", "h.A"))
        (self.root / "routes.tsv").write_text("http\tGET\t/a\th.A\t随便\t\n")
        with self.assertRaises(ValueError):
            self.check("routes")


class SourcesTest(unittest.TestCase):
    def test_every_listed_file_exists_once(self):
        rows = inventory.read(HERE / "sources.tsv", 6)
        self.assertEqual(len({row[0] for row in rows}), len(rows))
        for row in rows:
            self.assertTrue((HERE.parent.parent / row[0]).is_file(), row[0])
            self.assertTrue(all(row), row)


if __name__ == "__main__":
    unittest.main()
