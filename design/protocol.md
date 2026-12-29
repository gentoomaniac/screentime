# Protocol

Decided with the user on 2026-12-29.

## Transport

Protobuf messages over [Connect](https://connectrpc.com): the same `.proto` files and generated
Go code as gRPC, but over plain HTTP. It can be tried with curl, works behind any reverse proxy,
and a phone app can use it later. TLS always ([security.md](security.md)).

## Clients poll

Only clients connect; the server never calls a computer. A client polls every 30 seconds, so a
"lock now" from the web page takes effect within 30 seconds.

Each poll carries the computer's token and, per login on that computer:

- the budget day it reports for;
- the **total** minutes used on that budget day (not a delta), so a lost or repeated report
  changes nothing and after an outage the client just sends its latest totals;
- whether the account has admin rights on the computer (`sudo -l -U <user>`).

The answer is the current overall state, per login:

- minutes left (shared or own budget, extra minutes included);
- today's allowed and denied windows;
- the warning times and grace period;
- pending commands: lock now, log out now.

## Offline

While the server can't be reached, the client is in charge: it counts down from the last minutes
left it received and applies the last rules it has. Once back online it reports its totals and
takes the server's answer.
