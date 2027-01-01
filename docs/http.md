# MCP over HTTP

`lorecite mcp` serves one client on standard input and output. With `--http`, the same server answers many clients over HTTP. Every client must send a token.

## Start

Make a token and keep it in a file that only your user can read:

```sh
(umask 077 && openssl rand -hex 32 > ~/.lorecite-token)
./lorecite --config lorecite.yaml mcp --http 127.0.0.1:8080 --token-file ~/.lorecite-token
```

Keep this file outside every source and every Git checkout. The program indexes `.txt` files, so a file such as `token.txt` in a source would become a document.

The server writes the address to the standard error output when it listens. MCP is at the path `/mcp`, here `http://127.0.0.1:8080/mcp`. Ctrl-C or SIGTERM ends the server. Running requests then have 5 seconds to end, and the exit code is 0.

| Flag | Meaning |
|---|---|
| `--http ADDRESS` | `host:port`. Without a host, as in `:8080`, the server listens on 127.0.0.1 only. For all interfaces, write `0.0.0.0:8080` or `[::]:8080`. Port 0 takes a free port. |
| `--token-file FILE` | The file with the token. White space at its end is ignored. |
| `--allow-origin ORIGIN` | A web page that may call the server, see [browsers](#browsers). Repeat the flag for more than one. |

Instead of the file, the environment variable `LORECITE_TOKEN` can hold the token. With `--token-file`, the server takes the token from the file and ignores the variable, also when the file is empty or cannot be read: it then does not start. There is no flag for the token itself, because other users of the computer can see the arguments of a process.

The server does not start without a token or with a token that has fewer than 32 characters. The token can hold only visible ASCII characters and no spaces. The server also refuses the usual placeholders that nothing replaced, such as `${LORECITE_TOKEN}`, because everybody who reads the settings knows that text. The server reads it only at its start, so start it again after a change.

## Connect a client

The client sends the token in the header `Authorization: Bearer TOKEN`. [Clients](clients.md) has the entry for some clients. They read the token from an environment variable, so it is in no file of settings.

## Browsers

A browser sends the header `Origin` with the address of the web page. The server refuses every request with this header, unless `--allow-origin` names exactly this origin, for example `https://app.example.org` or `http://localhost:3000`. Leave out a default port, and write a host with other letters than ASCII in its `xn--` form. There is no wildcard. An allowed page needs the token too. Other clients do not send this header and need no flag.

## Answers without a result

The server checks the origin first, then the token, then the rest.

| Status | Reason |
|---|---|
| 403 | The origin is not allowed. Or the request came to a loopback address with another host name than `localhost` or a loopback address in the header `Host`. |
| 401 | The token is missing or wrong, or the request has more than one `Authorization` header. |
| 404 | The path is not `/mcp`. |
| 405 | The method is not POST. The server has no sessions and sends no messages of its own, so it does not need GET and DELETE. |
| 400 | The request is not valid MCP, the body is not exactly one JSON value, or `Accept` does not name both `application/json` and `text/event-stream`. A batch of messages is also refused: send one message in each request. |
| 413 | The body is larger than 1 MiB. |
| 415 | `Content-Type` is not `application/json`. |
| 431 | The headers are too large. |
| 503 | 16 requests run already. Try again after a second. |

## Limits

- At most 16 requests with a right token run at the same time. The server does not queue more, so its memory stays bounded.
- A client has 10 seconds to send the headers, at most about 20 KiB of them, and 30 seconds for the whole request. A call of a tool ends after 1 minute with an error, and an answer must end within 2 minutes. An unused connection is closed after 2 minutes.

## Use it from another computer

**The server has no TLS.** Over plain HTTP, everybody on the way can read the token and the answers. Outside your own computer, let the server listen on 127.0.0.1 and put a reverse proxy with TLS in front. The proxy must

- pass on the header `Authorization`, and `Origin` when a browser sends it,
- send the address of the server as `Host`, not the public name, because the server refuses other names on a loopback address.

With nginx, the second is the default:

```nginx
location = /mcp {
    proxy_pass http://127.0.0.1:8080;
}
```

With Caddy, set it:

```caddyfile
reverse_proxy /mcp 127.0.0.1:8080 {
    header_up Host {upstream_hostport}
}
```

## What this does not protect

- There is one token for all clients, and each client with it sees the same documents. The [policy](visibility.md) of the configuration decides which. For another group of readers, run a second server with its own configuration and token.
- The server does not limit how often a client tries a token. A random token of 32 characters or more cannot be guessed, but one that a person thought of can.
- The server does not write a log of requests, also not of those that it refuses with a status of the table above. Only a tool that fails, for example with `document not found`, gives a line on the standard error output, with the time, the tool and the error, but without the arguments. Use the log of the proxy for a log of all requests.
- The number of connections has no limit of its own. When strangers can reach the server, limit it in the proxy or the firewall.
- Each process of your user, and the administrator of the computer, can read the token file and the environment of the server.
