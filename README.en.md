# azzuraphp

[Bahasa Indonesia](README.md) · **English**

[![Tests and release](https://github.com/dypras666/azzuraphp/actions/workflows/rilis.yml/badge.svg)](https://github.com/dypras666/azzuraphp/actions/workflows/rilis.yml)

**Run PHP apps on a TV box or small server, without nginx and without a container.** azzuraphp is a single Go program that answers visitors, sends static files, and manages PHP-FPM. It supports most common `.htaccess` rules, and PHP workers exist only while they are needed.

## Benchmarks

A PHP 8.3 point-of-sale app with MariaDB, on a Fiberhome HG680P TV box (Amlogic S905X, 4 Cortex-A53 cores, 2 GB of RAM). The container is `serversideup/php:8.3-fpm-nginx-alpine` in Podman. All setups used the same PHP version and up to 6 PHP workers.

| | azzuraphp 0.2.0 | nginx + PHP-FPM | Container |
| --- | ---: | ---: | ---: |
| Requests per second, 10 users at once | 122 | 116 | 99.7 |
| Requests per second, 50 users at once | 115 | 106 | 94.5 |
| 95th percentile response time, 10 users | 165 ms | 180 ms | 209 ms |
| RAM just after starting | 14 MB | 15.9 MB | 23 MB |
| RAM with 10 users at once | 24.8 MB | 25.8 MB | 30.2 MB |
| RAM one minute after the load stops | 14.2 MB | 16.3 MB | 30 MB |
| Time from start to first response | 0.72 s | 0.7 s | 2.84 s |
| Static files per second, 8 at once | 806 | 821 | 683 |

How to read this:

- The gap with nginx is small, and nginx is slightly faster for static files. The main benefit over nginx is a simpler setup.
- The container keeps its 6 workers running all the time. The other two start workers only when needed, which explains part of the RAM difference.
- azzuraphp and nginx reached MariaDB through a Unix socket, and the container through the container network. With TCP instead of the socket, azzuraphp served 110 requests per second with 10 users.
- RAM is anonymous, shared, and kernel memory. The file cache is not counted.

All the numbers and charts are in [uji/hasil.md](uji/hasil.md) (in Indonesian).

## How it works

1. **Static files** in the web folder are sent directly.
2. **Other addresses** go to PHP: the requested `.php` script, or `index.php` in the web folder if the file doesn't exist. If there is an `.htaccess` file, its rules are followed.
3. **PHP workers** start when a request arrives and stop after one idle minute. Requests that don't get a worker yet wait in the order they arrived.
4. **Large uploads** are kept on disk until complete, then passed to PHP, so a slow visitor doesn't hold a worker. A large download made by PHP still uses one worker until it finishes.

These are never sent to visitors: files that start with a dot such as `.env` and `.git`, copies of code such as `config.php.bak`, PHP scripts in the `vendor` folder, and Composer's `composer.json`, `composer.lock`, and `auth.json`.

OPcache is on. `memory_limit` and the OPcache size are calculated from the RAM you give the app. PHP errors go to the log and are not shown to visitors.

## Install

You need PHP-FPM on the same machine, for example from `apt install php-fpm`. Binaries for Linux arm64 and amd64 are on the [releases page](https://github.com/dypras666/azzuraphp/releases). For arm64:

```sh
curl -fLO https://github.com/dypras666/azzuraphp/releases/latest/download/azzuraphp-linux-arm64
curl -fLO https://github.com/dypras666/azzuraphp/releases/latest/download/SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
sudo install -m 755 azzuraphp-linux-arm64 /usr/local/bin/azzuraphp
```

Use a PHP version released on or after 19 November 2026: 8.2.36, 8.3.37, 8.4.28, 8.5.13, or newer. Older versions are affected by CVE-2026-129289, so azzuraphp opens a new connection to PHP for every request that has a body. This is safe, but uses more CPU.

## Run

```sh
azzuraphp -port 8080 /srv/shop
```

If the folder contains `public/index.php`, only the `public` folder is open to visitors. Use `-web` to choose another folder.

An example systemd service:

```ini
[Service]
User=shop
Environment=TZ=Asia/Jakarta
StateDirectory=shop
ExecStart=/usr/local/bin/azzuraphp -port 8080 -memori 256 -kerja /var/lib/shop /srv/shop
MemoryMax=256M
KillMode=mixed
Restart=always

[Install]
WantedBy=multi-user.target
```

With `KillMode=mixed`, requests in progress are finished before the service stops. PHP can read the service's environment variables through `getenv()` and `$_ENV`.

If MariaDB or MySQL runs on the same machine, use `localhost` as the database address, not `127.0.0.1`. PHP then uses the Unix socket. In the point-of-sale app, this lowered the CPU use of the whole app by 13 to 15%.

## Options

The option names are in Indonesian.

| Option | Default | Meaning |
| --- | --- | --- |
| `-port` | `PORT` variable, or `8080` | Port to listen on |
| `-alamat` | all addresses | Address to listen on |
| `-web` | `public`, or the app folder | Folder that is open to visitors |
| `-pekerja` | `4` | PHP requests handled at the same time, up to 256 |
| `-memori` | `256` | RAM for the app in MB, used to calculate `memory_limit` and OPcache |
| `-unggah` | `100` | Largest upload in MB |
| `-fpm` | searched in `PATH` and `/usr/sbin` | PHP-FPM program |
| `-kerja` | a temporary folder in `/tmp` | Where sessions and temporary uploads are kept. Set this to keep sessions after a restart, and to keep large uploads out of RAM on systems where `/tmp` is in RAM |
| `-d name=value` | | Extra php.ini setting, can be repeated |

You can also put PHP settings in a `.user.ini` file in the web folder. To change how many CPU cores the server uses, set the `GOMAXPROCS` variable. The default is one core for every eight workers.

### Fixed limits

- The address, cookies, and other headers of one request can be up to 32 KB in total.
- When all workers are busy, the next 256 requests wait for up to one minute.
- A PHP request can run for up to five minutes, including the time to send the response and any work after `fastcgi_finish_request()`. Run longer jobs with cron. WordPress's `wp-cron.php` is an exception.
- An upload is cut off if no data arrives for one minute.
- Uploads waiting on disk can take up to four times the `-unggah` value in total. Beyond that, new ones get a 503.
- Response headers from PHP, including cookies, can be up to 32 KB. Anything larger returns a 502.
- The number of open connections is limited to twice the `-memori` value, for example 512 for 256 MB. When it is full, idle connections are closed first.

Keep the web folder on the machine's own storage. If it is on a NAS or a sleeping disk, every visitor waits until the disk responds.

Behind Cloudflare Tunnel, the visitor's address and HTTPS are read from `CF-Connecting-IP` and `X-Forwarded-Proto`. Both are trusted only when they come from the same machine.

## .htaccess

`.htaccess` files in the web folder and all folders below it are followed. Changes take effect within one second, without a restart.

| For | Supported |
| --- | --- |
| Clean URLs | `RewriteEngine`, `RewriteRule`, `RewriteCond`, `RewriteBase`, `RewriteOptions`, `FallbackResource`, `DirectoryIndex`, `DirectorySlash` |
| Redirects | `Redirect`, `RedirectMatch`, `RedirectPermanent`, `RedirectTemp` |
| Access control | `Require`, `<RequireAll>`, `<RequireAny>`, `<RequireNone>`, `Order`, `Allow`, `Deny`, `Satisfy`, `SSLRequireSSL` |
| Password-protected folders | `AuthType Basic`, `AuthName`, `AuthUserFile` |
| Error pages | `ErrorDocument` |
| Response headers | `Header`, `RequestHeader`, `ExpiresActive`, `ExpiresByType`, `ExpiresDefault` |
| File types | `AddType`, `ForceType`, `AddCharset`, `AddDefaultCharset`, `AddEncoding` |
| Variables and PHP settings | `SetEnv`, `UnsetEnv`, `PassEnv`, `SetEnvIf`, `BrowserMatch`, `php_value`, `php_flag` |
| Conditional sections | `<Files>`, `<FilesMatch>`, `<Limit>`, `<LimitExcept>`, `<IfModule>`, `<IfDefine>`, `<IfVersion>` |

WordPress writes its own `.htaccess` when you save the permalink settings, just like on Apache.

The behavior is compared with Apache 2.4 using more than 100 example rules in [htaccess.txt](src/testdata/htaccess.txt), including the default rules of WordPress, Laravel, CodeIgniter, Symfony, Joomla, and Drupal. Intentional differences are explained in that file. The most noticeable ones:

- Unsupported directives are skipped and noted in the log. A directive with a mistake makes its folder return a 500, as on Apache.
- Only `.php` files are run. Other extensions registered as PHP, such as `.html`, are blocked so their code isn't sent as plain text.
- Without a `RewriteRule`, addresses that have no file still go to `index.php`.
- If a pattern is too complex to check completely, usually because the address is thousands of characters long, the response is a 500, so a block rule can't be bypassed. Apache has a higher limit and treats such a pattern as not matching.

## Not supported yet

- In `.htaccess`: `<If>`, `Require expr`, `AuthType Digest`, `AuthGroupFile`, `AuthMerging`, `Options MultiViews`, and `RewriteRule` with the `P` flag.
- `X-Accel-Redirect`, `X-Sendfile`, and WebSocket.
- gzip compression. Behind Cloudflare, Cloudflare does the compression.

## Build and test

`sh bangun.sh` runs the tests, then builds the arm64 and amd64 binaries in the `dist` folder. It needs Go 1.27 and no external libraries.

Tests with a real PHP-FPM also run if PHP-FPM is on the machine. GitHub runs them on an arm64 machine for every change. To choose another PHP-FPM:

```sh
UJI_FPM=/usr/sbin/php-fpm8.3 go test ./src
```

If `UJI_HTTPD` contains the path to Apache, for example `/usr/sbin/apache2`, all the `.htaccess` examples also run on Apache and the results are compared.

## Questions and bugs

Ask questions in [Q&A](https://github.com/dypras666/azzuraphp/discussions/categories/q-a), in English or Indonesian. Report bugs in the [issues](https://github.com/dypras666/azzuraphp/issues).

## Related

[AzzuraPanel](https://github.com/dypras666/azzurapanel/blob/main/README.en.md) is a light server panel for the same kind of devices. azzuraphp is a separate program and is not built into the panel yet.

## License

[MIT](LICENSE)
