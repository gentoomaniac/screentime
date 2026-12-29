# Copyright 2026 Marco Siebecke
# Distributed under the terms of the GNU General Public License v2

EAPI=8

inherit acct-group

# The children's accounts go into this group; the PAM check skips everybody else (docs/pam.md).
ACCT_GROUP_ID=-1
