# Copyright 2026 Marco Siebecke
# Distributed under the terms of the GNU General Public License v2

EAPI=8

inherit acct-user

DESCRIPTION="User for the screentime server"
ACCT_USER_ID=-1
ACCT_USER_GROUPS=( screentime-server )
ACCT_USER_HOME=/var/lib/screentime-server

acct-user_add_deps
