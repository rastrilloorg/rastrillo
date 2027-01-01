package migrate_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	driver "github.com/go-sql-driver/mysql"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/migrate"
)

const mysql = dialect.MySQL

var errStop = errors.New("the process was killed here")

// fiveSteps has each kind of statement whose half-finished state differs.
const fiveSteps = `CREATE TABLE people (id INT PRIMARY KEY, name TEXT);
	INSERT INTO people VALUES (1, 'a');
	ALTER TABLE people ADD COLUMN age INT, ADD COLUMN sold INT;
	UPDATE people SET age = COALESCE(age, 0) + 1;
	CREATE INDEX people_age ON people (age);
	RENAME TABLE people TO folk;
	DROP TABLE spare;`

func TestMySQLResumesFromEveryPoint(t *testing.T) {
	servertest.MySQL(t)
	// 0 and 1 are before and after the first statement, and so on. The two
	// that change data have a third, once their progress is written. The
	// last three are around the end of the migration.
	for point := range 2*7 + 2 + 3 {
		t.Run(fmt.Sprint("point ", point), func(t *testing.T) {
			database := servertest.OpenMySQL(t)
			_, err := database.Exec(`CREATE TABLE spare (id INT)`)
			if err != nil {
				t.Fatal(err)
			}
			passed := 0
			ctx := migrate.WithPause(context.Background(), func() error {
				passed++
				if passed == point+1 {
					return errStop
				}
				return nil
			})
			set := files("app", fiveSteps)
			_, err = migrate.Apply(ctx, migrate.Pool(database), set)
			if !errors.Is(err, errStop) {
				t.Fatalf("err = %v, want the stop", err)
			}
			result := apply(t, database, set)
			if len(result.Applied) != 1 {
				t.Errorf("Applied = %v", result.Applied)
			}
			if age := ask[int](t, database,
				`SELECT age FROM folk`); age != 1 {
				t.Errorf("age = %d, want the update to run once", age)
			}
			if rows := ask[int](t, database, `SELECT COUNT(*) FROM
				rastrillo_migration_steps`); rows != 0 {
				t.Errorf("%d rows of progress are left", rows)
			}
		})
	}
}

func TestMySQLRefusesToResumeAChangedStart(t *testing.T) {
	database := servertest.OpenMySQL(t)
	bad := people + `INSERT INTO nowhere VALUES (1);`
	pool := migrate.Pool(database)
	_, err := migrate.Apply(context.Background(), pool, files("app", bad))
	if err == nil {
		t.Fatal("no error")
	}
	changed := strings.Replace(people, "40", "50", 1)
	_, err = migrate.Apply(context.Background(), pool,
		files("app", changed+`INSERT INTO people VALUES (1, 'a');`))
	if err == nil || !strings.Contains(err.Error(), "already run") {
		t.Errorf("err = %v, want a refusal", err)
	}
}

func TestMySQLLetsAReleaseMendAFailedSchemaChange(t *testing.T) {
	database := servertest.OpenMySQL(t)
	_, err := migrate.Apply(context.Background(), migrate.Pool(database),
		files("app", people+`CREATE INDEX named ON people (nome);`))
	if err == nil || !strings.Contains(err.Error(), "statement 2") {
		t.Fatalf("err = %v, want one naming statement 2", err)
	}
	apply(t, database, files("app", people+
		`CREATE INDEX named ON people (name);`))
}

func TestMySQLRefusesWhatItCannotResume(t *testing.T) {
	database := servertest.OpenMySQL(t)
	for _, statement := range []string{
		`CREATE VIEW v AS SELECT 1`, `SET FOREIGN_KEY_CHECKS = 0`,
		`CREATE TABLE b AS SELECT * FROM a`, `TRUNCATE TABLE a`,
		`COMMIT`, `/*!40000 DROP TABLE a */`,
		`CREATE TRIGGER t BEFORE INSERT ON a FOR EACH ROW SET @x = 1`,
		`RENAME TABLE a TO c, b TO a, c TO b`,
		`ALTER TABLE a EXCHANGE PARTITION p WITH TABLE b`,
		`CREATE TABLE b (id INT) ENGINE = MyISAM`,
		`CREATE TABLE b (id INT) ENGINE 'MyISAM'`,
		"CREATE TABLE b (id INT) ENGINE = `MyISAM`",
		`ALTER TABLE a COMMENT 'b' ENGINE = MyISAM`,
		`ALTER TABLE a ENGINE = InnoDB, ENGINE MyISAM`,
		`CREATE TABLE café (id INT)`, "CREATE TABLE `b``c` (id INT)",
		`ALTER TABLE a . b ADD c INT`,
		`ALTER TABLE a DROP COLUMN café, ADD COLUMN café INT`,
		"ALTER TABLE a DROP `b``c`, ADD `b``c` INT",
		`ALTER TABLE a DROP COLUMN id RESTRICT, ADD COLUMN id INT`,
		`ALTER TABLE a ADD (café INT, id INT)`,
		"ALTER TABLE a DROP COLUMN `café`, ADD COLUMN café INT",
		"ALTER TABLE a DROP COLUMN `café`, CHANGE COLUMN id café INT",
		"ALTER TABLE a DROP COLUMN `indexé`, ADD COLUMN indexé INT",
		"ALTER TABLE a DROP COLUMN `keyé`, ADD keyé INT",
		"ALTER TABLE a DROP COLUMN `column$id`, ADD column$id INT",
		"ALTER TABLE a DROP `index$a`, ADD index$a INT",
		`ALTER TABLE a AUTO_INCREMENT = 100`,
		`ALTER TABLE a ENGINE = InnoDB AUTO_INCREMENT 100`,
		`CREATE TABLE b TABLE a`, `CREATE TABLE b ENGINE = InnoDB TABLE a`,
		`CREATE TABLE b IGNORE TABLE a`,
		`ALTER TABLE a DROP PARTITION p`,
		`INSERT INTO a VALUES (CONNECTION_ID())`,
		`SELECT MAX(id) INTO @most FROM a`,
		`UPDATE a SET id = @most`,
		`UPDATE a SET id = LAST_INSERT_ID()`,
		`UPDATE a SET id = @@identity`,
		`ALTER TABLE a TRUNCATE PARTITION p`,
		`ALTER TABLE a DISCARD TABLESPACE`,
		`ALTER TABLE a DROP COLUMN id, ADD COLUMN ID INT`,
		"ALTER TABLE a DROP id, ADD (b INT, `id` INT)",
		`ALTER TABLE a RENAME COLUMN id TO b, RENAME COLUMN b TO id`,
		`ALTER TABLE a CHANGE id b INT, CHANGE COLUMN b id INT`,
	} {
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database),
			files("app", `CREATE TABLE a (id INT);`+statement))
		// MySQL's own errors name the statement too, with a colon.
		if err == nil || !strings.Contains(err.Error(), "statement 2 ") {
			t.Errorf("%s: err = %v, want a refusal", statement, err)
		}
	}
	if rows := ask[int](t, database, `SELECT COUNT(*) FROM
		information_schema.tables WHERE table_schema = DATABASE()
		AND table_name = 'a'`); rows != 0 {
		t.Error("a statement ran before the refusal")
	}
}

func TestMySQLTakesTheUsualChangesToATable(t *testing.T) {
	database := servertest.OpenMySQL(t)
	apply(t, database, files("app", people+`ALTER TABLE people
		ADD COLUMN (age INT, size DECIMAL(5,2)), ADD key_of INT,
		ADD CONSTRAINT grown CHECK (age > 0), ADD INDEX by_age (age);
		ALTER TABLE people CHANGE COLUMN age age BIGINT NOT NULL,
			MODIFY size INT DEFAULT 1, DROP INDEX by_age,
			ADD INDEX by_age (age, size), DROP key_of, DROP CHECK grown,
			COMMENT = 'a, b';
		ALTER TABLE people ALTER COLUMN size SET DEFAULT 2;
		ALTER TABLE people CONVERT TO CHARACTER SET utf8mb4,
			ALGORITHM = COPY, LOCK = SHARED;
		CREATE TABLE cars (engine VARCHAR(9), `+"`café` INT, `table` INT"+`,
			id INT AUTO_INCREMENT PRIMARY KEY) ENGINE=InnoDB
			AUTO_INCREMENT = 100;
		ALTER TABLE cars MODIFY id BIGINT AUTO_INCREMENT;
		ALTER TABLE cars ADD COLUMN sold INT AFTER engine, ENGINE = InnoDB,
			DROP `+"`café`"+`;
		CREATE INDEX by_sold USING BTREE ON cars (sold);`))
}

func TestMySQLKeepsSchemaChangesOutOfGoMigrations(t *testing.T) {
	database := openWith(t, nil, func(config *driver.Config) {
		config.MultiStatements = true
	})
	for _, run := range []func(context.Context, migrate.Tx) error{
		func(ctx context.Context, tx migrate.Tx) error {
			_, err := tx.ExecContext(ctx, `/* hidden */ ALTER TABLE people
				ADD COLUMN age INT`)
			return err
		},
		func(ctx context.Context, tx migrate.Tx) error {
			_, err := tx.PrepareContext(ctx, `DROP TABLE people`)
			return err
		},
		func(ctx context.Context, tx migrate.Tx) error {
			rows, err := tx.QueryContext(ctx, `DROP TABLE people`)
			if err == nil {
				err = errors.Join(rows.Err(), rows.Close())
			}
			return err
		},
		func(ctx context.Context, tx migrate.Tx) error {
			// The error only comes with a row that is read.
			_ = tx.QueryRowContext(ctx, `DROP TABLE people`)
			return nil
		},
		func(ctx context.Context, tx migrate.Tx) error {
			_, err := tx.ExecContext(ctx,
				`DELETE FROM people; DROP TABLE people`)
			return err
		},
	} {
		set := appFiles("app", people).On(mysql).Add(migrate.Migration{
			ID: "0002_go",
			Fn: func(ctx context.Context, tx migrate.Tx) error {
				_, err := tx.ExecContext(ctx,
					`INSERT INTO people VALUES (1, 'a')`)
				rows := 0
				err = errors.Join(err, tx.QueryRowContext(ctx,
					`SELECT COUNT(*) FROM people`).Scan(&rows))
				if err != nil || rows != 1 {
					t.Fatalf("inside, %d people, %v", rows, err)
				}
				return run(ctx, tx)
			}})
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database), set)
		if err == nil || !strings.Contains(err.Error(), "Go migration") {
			t.Errorf("err = %v, want a refusal", err)
		}
		if there := ask[int](t, database, `SELECT COUNT(*) FROM
			information_schema.tables WHERE table_schema = DATABASE()
			AND table_name = 'people'`); there != 1 {
			t.Fatal("the table was dropped")
		}
		if rows := ask[int](t, database,
			`SELECT COUNT(*) FROM people`); rows != 0 {
			t.Fatal("what it wrote before the refusal was kept")
		}
	}
}

func TestMySQLTakesQuotesApartAsTheServerDoes(t *testing.T) {
	database := servertest.OpenMySQL(t)
	apply(t, database, files("app", "CREATE TABLE `odd;name` (id INT, "+
		"word TEXT); # a ; comment\n"+
		"INSERT INTO `odd;name` VALUES (1, 'back\\'s;lash'), "+
		"(2, \"two;\"\"quotes\"); /* ; */ -- ;\n"+
		"INSERT INTO `odd;name` VALUES (3, '--;')"))
	got := ask[string](t, database, "SELECT GROUP_CONCAT(word ORDER BY id "+
		"SEPARATOR '|') FROM `odd;name`")
	if want := `back's;lash|two;"quotes|--;`; got != want {
		t.Errorf("words = %s, want %s", got, want)
	}
}

func TestMySQLReportsAConnectionLostWhileWaiting(t *testing.T) {
	database := servertest.OpenMySQL(t)
	conn, err := database.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	apply(t, database, files("app", people))
	held := false
	err = conn.QueryRowContext(context.Background(),
		`SELECT GET_LOCK(CONCAT('rastrillo_migrations:',
			MD5(DATABASE())), 0)`).Scan(&held)
	if err != nil || !held {
		t.Fatalf("take the lock: %v, %v", held, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300e6)
	defer cancel()
	_, err = migrate.Apply(ctx, migrate.Pool(database), files("app", people))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the deadline", err)
	}
}
