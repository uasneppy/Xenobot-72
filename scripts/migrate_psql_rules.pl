#!/usr/bin/env perl
# The migration rules scripts/migrate_psql.sh shares with xenobot/db/migrations/runner.go (DB-09).
# Each mode reads one migration on standard input.
#
#   wrap     prints it with every ADD CONSTRAINT statement of the shared rule wrapped in a DO block
#            that ignores only a constraint which already exists (runner.go: wrapAddConstraints).
#   matches  prints each statement the rule wraps, followed by a NUL byte (used by the Go test
#            TestAddConstraintRuleMatchesPsql).
#   check    exits 1 naming the statement when the file holds a top-level START TRANSACTION, END,
#            ROLLBACK or ABORT (runner.go: isRefusedTransactionStatement); a top-level BEGIN or
#            COMMIT is stripped by the caller, as the runner strips it.
#
# The rule: a statement that starts at the beginning of a line with ALTER TABLE <name> ADD CONSTRAINT
# <name>, in any letter case, not indented, without ONLY, up to its first semicolon, and not inside a
# comment, a quoted string or a dollar-quoted block. The scan below consumes those regions whole, left
# to right, exactly as runner.go's addConstraintMatches does.
use strict;
use warnings;

my $mode = shift @ARGV // '';
local $/;
my $sql = <STDIN> // '';

my $opaque = qr{
    --[^\n]*
  | /\*.*?\*/
  | '(?:[^']|'')*+'
  | "(?:[^"]|"")*+"
  | \$([A-Za-z0-9_]*)\$.*?\$\g{-1}\$
}xs;
# \s and \S are spelled out as RE2's (Go's) classes: Perl's \s also takes a vertical tab.
my $sp = qr/[ \t\n\f\r]/;
my $word = qr/[^ \t\n\f\r]/;
my $rule = qr{^ALTER$sp+TABLE$sp+($word+)$sp+ADD$sp+CONSTRAINT$sp+($word+)$sp+([^;]+);}im;

if ($mode eq 'wrap') {
    $sql =~ s{($opaque)|$rule}{
        defined $1 ? $1
          : "DO \$\$ BEGIN\n    ALTER TABLE $3 ADD CONSTRAINT $4 $5;\nEXCEPTION\n    WHEN duplicate_object THEN NULL;\nEND \$\$;"
    }ge;
    print $sql;
    exit 0;
}

if ($mode eq 'matches') {
    while ($sql =~ m{($opaque)|($rule)}g) {
        print "$3\0" if !defined $1;
    }
    exit 0;
}

if ($mode eq 'check') {
    # Blank out every comment, string and dollar-quoted block, then read the top-level statements.
    (my $top = $sql) =~ s{$opaque}{ }g;
    for my $stmt (split /;/, $top) {
        my $words = uc join ' ', split ' ', $stmt;
        if ($words =~ /\A(?:START TRANSACTION|(?:END|ROLLBACK|ABORT)(?: WORK| TRANSACTION)?)\z/) {
            print STDERR "top-level $words is not allowed in a migration\n";
            exit 1;
        }
    }
    exit 0;
}

print STDERR "usage: migrate_psql_rules.pl wrap|matches|check < migration.sql\n";
exit 2;
