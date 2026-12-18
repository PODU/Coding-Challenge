# Coding-Challenge

My solutions to John Crickett's [Coding Challenges](https://codingchallenges.fyi/).
Each folder is a self-contained project with its own README.

| # | Project | Language | Description |
|---|---------|----------|-------------|
| 1 | [01-wc](01-wc/) | Go | Counts lines, words, characters and bytes, matching GNU wc output. |
| 2 | [02-json-parser](02-json-parser/) | Go | Hand-written lexer and recursive-descent parser that validates JSON. |
| 3 | [03-compression](03-compression/) | Go | Lossless file compressor and decompressor using Huffman coding. |
| 4 | [04-cut](04-cut/) | Go | Cuts fields, bytes or characters out of each line of input. |
| 5 | [05-load-balancer](05-load-balancer/) | Go | HTTP load balancer with round-robin scheduling and health checks. |
| 6 | [06-sort](06-sort/) | Rust | sort clone with several algorithms, unique/random modes and external merge sort. |
| 7 | [07-calculator](07-calculator/) | Python | Expression calculator using the shunting-yard algorithm. |
| 8 | [08-redis-server](08-redis-server/) | Go | Redis-compatible server speaking RESP, with expiry and persistence. |
| 9 | [09-grep](09-grep/) | Go | Searches files for regex matches, with recursion, inversion and case options. |
| 10 | [10-uniq](10-uniq/) | Go | Filters or counts adjacent duplicate lines. |
| 11 | [11-web-server](11-web-server/) | Go | Concurrent HTTP server that serves static files. |
| 12 | [12-url-shortener](12-url-shortener/) | Go | Web service that turns long URLs into short codes and redirects them. |
| 13 | [13-diff-tool](13-diff-tool/) | Go | Line-by-line file diff built on the longest common subsequence. |
| 14 | [14-build-your-own-shell](14-build-your-own-shell/) | Go | Interactive shell with built-ins, pipes and command history. |
| 15 | [15-build-your-own-cat](15-build-your-own-cat/) | Go | Concatenates files to stdout, with line numbering options. |
| 16 | [16-irc-client](16-irc-client/) | Go | Terminal IRC client that joins channels and chats. |
| 17 | [17-memcached-server](17-memcached-server/) | Go | Memcached-compatible server supporting the text protocol. |
| 18 | [18-spotify-client](18-spotify-client/) | Python | Command-line Spotify client for searching and controlling playback. |
| 19 | [19-discord-bot](19-discord-bot/) | TypeScript | Discord bot with quotes, challenge lookups and slash commands. |
| 20 | [20-linkedin-carousel](20-linkedin-carousel/) | Python | Turns a Markdown post into a LinkedIn carousel PDF. |
| 21 | [21-sed](21-sed/) | Go | Stream editor supporting substitution, line selection and in-place edits. |
| 22 | [22-dns-resolver](22-dns-resolver/) | Go | Resolves domain names by querying root, TLD and authoritative servers. |
| 23 | [23-traceroute](23-traceroute/) | Go | Traces the network hops to a host using TTL-limited probes. |
| 24 | [24-realtime-chat](24-realtime-chat/) | Go | Chat server and client with rooms over TCP and WebSockets. |
| 25 | [25-build-your-own-nats](25-build-your-own-nats/) | Go | Message broker implementing the NATS publish/subscribe protocol. |
| 26 | [26-build-your-own-git](26-build-your-own-git/) | Go | Git-compatible client: init, add, commit, log and push over smart HTTP. |
| 27 | [27-rate-limiter](27-rate-limiter/) | Go | Token bucket, fixed and sliding window rate limiters behind an HTTP API. |
| 28 | [28-ntp-client](28-ntp-client/) | Go | Queries NTP servers and reports clock offset and delay. |
| 29 | [29-scheduling-automation](29-scheduling-automation/) | Python | Calendly-style booking app that finds free slots across calendars. |
| 30 | [30-lisp-interpreter](30-lisp-interpreter/) | Python | Scheme-flavoured Lisp interpreter with closures and a REPL. |
| 31 | [31-qr-code-generator](31-qr-code-generator/) | Python | Encodes text into QR codes with error correction and masking. |
| 32 | [32-crontab-tool](32-crontab-tool/) | Go | Parses cron expressions, explains them and runs scheduled jobs. |
| 33 | [33-head](33-head/) | Go | Prints the first lines or bytes of files. |
| 34 | [34-jq](34-jq/) | Go | Command-line JSON processor implementing a large subset of jq filters. |
| 35 | [35-google-keep](35-google-keep/) | TypeScript | Sticky-note app with a REST API, logins, labels and search. |
| 36 | [36-pong](36-pong/) | TypeScript | Browser Pong with a computer opponent. |
| 37 | [37-redis-cli-tool](37-redis-cli-tool/) | Go | Interactive Redis command-line client speaking RESP. |
| 38 | [38-network-modelling](38-network-modelling/) | Python | Offline command-line tool for modelling IP networks and routing. |
| 39 | [39-social-media](39-social-media/) | Go | Schedules and publishes posts to social networks through a work queue. |
| 40 | [40-curl](40-curl/) | Go | HTTP client for GET, POST, PUT and DELETE with headers and verbose mode. |
| 41 | [41-load-tester](41-load-tester/) | Go | Fires concurrent HTTP requests and reports latency percentiles. |
| 42 | [42-tr](42-tr/) | Go | Translates, squeezes and deletes characters, with character classes. |
| 43 | [43-tetris](43-tetris/) | TypeScript | Browser Tetris with scoring, levels and piece preview. |
| 44 | [44-dns-forwarder](44-dns-forwarder/) | Go | Forwards DNS queries upstream and caches the answers. |
| 45 | [45-port-scanner](45-port-scanner/) | Go | Concurrent TCP port scanner with host and port ranges. |
| 46 | [46-yq](46-yq/) | Go | YAML processor with jq-style query expressions. |
| 47 | [47-chrome-new-tab-extension](47-chrome-new-tab-extension/) | TypeScript | Chrome extension that replaces the new tab page with a dashboard. |
| 48 | [48-data-privacy](48-data-privacy/) | Go | Service that tokenises sensitive data and stores it encrypted. |
| 49 | [49-password-cracker](49-password-cracker/) | Go | Cracks hashes by brute force, wordlists and rainbow tables. |
| 50 | [50-xargs](50-xargs/) | Go | Builds and runs commands from standard input, optionally in parallel. |
| 51 | [51-http-forward-proxy](51-http-forward-proxy/) | Go | Forward proxy with HTTPS tunnelling and a host blocklist. |
| 52 | [52-docker](52-docker/) | Go | Tiny docker run: pulls a Docker Hub image and runs a command inside it. |
| 53 | [53-bloom-filter](53-bloom-filter/) | Go | Spell checker backed by a Bloom filter saved to disk. |
| 54 | [54-tar](54-tar/) | Go | Creates, lists and extracts tar archives. |
| 55 | [55-xxd](55-xxd/) | Go | Makes hex dumps of files and reverses them back to binary. |
| 56 | [56-chess](56-chess/) | Go | Chess engine with full move rules and a minimax computer player. |
| 57 | [57-snake](57-snake/) | Python | Classic Snake game. |
| 58 | [58-password-manager](58-password-manager/) | Go | Encrypted command-line password vault with a master password. |
| 59 | [59-netcat](59-netcat/) | Go | Reads and writes data across TCP and UDP connections. |
| 60 | [60-pastebin](60-pastebin/) | Go | Web app for sharing text snippets with expiry. |
| 61 | [61-dropbox](61-dropbox/) | Go | Syncs files between clients through a central server. |
| 62 | [62-git-contributions](62-git-contributions/) | Go | Draws a GitHub-style contribution heatmap from git history. |
| 63 | [63-space-invaders](63-space-invaders/) | TypeScript | Browser Space Invaders with waves, bunkers and scoring. |
| 64 | [64-spotify-playlist](64-spotify-playlist/) | Python | Backs up and restores Spotify playlists. |
| 65 | [65-minesweeper](65-minesweeper/) | TypeScript | Minesweeper in the terminal with flagging and difficulty levels. |
| 66 | [66-zip-file-cracker](66-zip-file-cracker/) | Python | Recovers ZIP passwords by brute force and wordlists. |
| 67 | [67-yaml-parser](67-yaml-parser/) | Go | Parses YAML documents into native values. |
| 68 | [68-blogging-software](68-blogging-software/) | Go | Blog engine with posts, Markdown rendering and an admin area. |
| 69 | [69-notion-clone](69-notion-clone/) | TypeScript | Block-based document editor with pages and nested blocks. |
| 70 | [70-memcached-cli](70-memcached-cli/) | Go | Command-line client for talking to Memcached servers. |
| 71 | [71-wheel-of-names](71-wheel-of-names/) | TypeScript | Spinning wheel that picks a random name. |
| 72 | [72-sudoku](72-sudoku/) | Go | Sudoku solver and puzzle generator. |
| 73 | [73-text-editor](73-text-editor/) | Go | Modal terminal text editor in the style of kilo and vim, with search. |
| 74 | [74-asteroids](74-asteroids/) | TypeScript | Browser Asteroids with vector graphics and physics. |
| 75 | [75-duplicate-file](75-duplicate-file/) | Go | Finds duplicate files by size and content hash. |
| 76 | [76-video-chat-app](76-video-chat-app/) | TypeScript | Peer-to-peer video calls over WebRTC with a signalling server. |
| 77 | [77-static-site-generator](77-static-site-generator/) | Go | Builds a website from Markdown content and templates. |
| 78 | [78-uptime-monitoring](78-uptime-monitoring/) | Go | Checks HTTP and TCP endpoints on a schedule and alerts on outages. |
| 79 | [79-socat](79-socat/) | Go | Relays data between two bidirectional streams. |
| 80 | [80-ocr](80-ocr/) | Python | Recognises text in images. |
| 81 | [81-brainfuck-interpreter](81-brainfuck-interpreter/) | Go | Brainfuck interpreter with a bytecode compiler and optimisation passes. |
| 82 | [82-markdown-to-pdf](82-markdown-to-pdf/) | Python | Converts Markdown documents into styled PDFs. |
| 83 | [83-markdown-presentation](83-markdown-presentation/) | TypeScript | Turns a Markdown file into a slide deck. |
| 84 | [84-mandelbrot-set](84-mandelbrot-set/) | Go | Renders the Mandelbrot set to PNG images. |
| 85 | [85-time-zone-converter](85-time-zone-converter/) | Go | Converts times between time zones from the command line. |
| 86 | [86-strace](86-strace/) | Go | Traces the system calls a process makes. |
| 87 | [87-code-comment](87-code-comment/) | Go | Strips comments from source code in many languages. |
| 88 | [88-top](88-top/) | Go | Live terminal view of running processes and resource use. |
| 89 | [89-eliza](89-eliza/) | Python | The classic ELIZA chatbot driven by a pattern script. |
| 90 | [90-smtp-server](90-smtp-server/) | Go | Mail server that accepts and stores email over SMTP. |
| 91 | [91-monkeytype](91-monkeytype/) | TypeScript | Typing speed test with WPM and accuracy stats. |
| 92 | [92-loc-counter](92-loc-counter/) | Go | Counts code, comment and blank lines by language. |
| 93 | [93-which](93-which/) | Go | Finds where executables live on the PATH. |
| 94 | [94-dhcp-client](94-dhcp-client/) | Go | Requests an IP address lease from a DHCP server. |
| 95 | [95-forth-interpreter](95-forth-interpreter/) | Python | Interpreter for the Forth stack-based language. |
| 96 | [96-whois](96-whois/) | Go | Looks up domain registration details, following referrals. |
| 97 | [97-bitcask](97-bitcask/) | Go | Log-structured key-value store with merging and hint files. |
| 98 | [98-spelling-correction](98-spelling-correction/) | Python | Suggests corrections for misspelled words. |
| 99 | [99-language-server](99-language-server/) | Go | LSP server offering diagnostics, completion and hover. |
| 100 | [100-bittorrent-client](100-bittorrent-client/) | Go | Downloads single-file torrents from peers via an HTTP tracker. |
| 101 | [101-echo-server](101-echo-server/) | Go | Server that echoes back whatever clients send, over TCP and UDP. |
| 102 | [102-llm-powered](102-llm-powered/) | Python | Terminal chatbot on Claude with streaming replies and memory. |
| 103 | [103-software-teleprompter](103-software-teleprompter/) | TypeScript | Scrolling teleprompter with speed and mirror controls. |
| 104 | [104-mcp-server](104-mcp-server/) | Go | Model Context Protocol server exposing tools to AI agents. |
| 105 | [105-top-programming](105-top-programming/) | Go | Aggregates the top programming stories from Hacker News into one feed. |
| 106 | [106-json-validator](106-json-validator/) | Go | Validates JSON documents against a JSON Schema and reports every error. |
| 107 | [107-loom-clone](107-loom-clone/) | TypeScript | Records the screen and camera and shares the video. |
| 108 | [108-online-coding](108-online-coding/) | TypeScript | Browser code editor that runs Python and JavaScript in a sandbox. |
| 109 | [109-ebook-reader](109-ebook-reader/) | TypeScript | EPUB reader built on a headless EPUB parser. |
| 110 | [110-rtfm-for-me](110-rtfm-for-me/) | Python | AI agent that answers questions from man pages and docs. |
| 111 | [111-ai-agent-scheduling](111-ai-agent-scheduling/) | Python | Runs AI agent tasks on a cron schedule and emails the results. |
| 112 | [112-ai-coding-agent](112-ai-coding-agent/) | Python | Agent that reads, edits and runs code to finish tasks. |
| 113 | [113-ai-writing-detector](113-ai-writing-detector/) | Python | Estimates whether a piece of text was written by AI. |
| 114 | [114-gzip](114-gzip/) | Go | Compresses and decompresses files in the gzip format. |
| 115 | [115-code-sherpa](115-code-sherpa/) | Python | Indexes a repository and answers questions about the code. |
| 116 | [116-awk](116-awk/) | Go | Pattern-scanning and text-processing language. |
| 117 | [117-ai-powered-support](117-ai-powered-support/) | Python | Customer support bot that answers from a knowledge base. |
| 118 | [118-comm](118-comm/) | Go | Compares two sorted files line by line. |
| 119 | [119-ai-pong-player](119-ai-pong-player/) | Python | Learns to play Atari Pong from screen pixels with policy-gradient RL. |
| 120 | [120-md5sum](120-md5sum/) | Go | Computes and checks MD5 checksums. |
| 121 | [121-dd](121-dd/) | Go | Copies and converts data in blocks. |
| 122 | [122-ai-powered-contract](122-ai-powered-contract/) | Python | Agent that reviews contracts and flags risky clauses. |
| 123 | [123-database-driven](123-database-driven/) | Python | Wiki that an LLM writes and keeps current in a database. |
| 124 | [124-du](124-du/) | Go | Reports disk usage of files and directories. |
| 125 | [125-online-diff](125-online-diff/) | TypeScript | Web app that shows side-by-side diffs of two texts. |
| 126 | [126-background-removal](126-background-removal/) | Python | Removes the background from images. |
| 127 | [127-tmux](127-tmux/) | Go | Terminal multiplexer with sessions, windows and panes. |
| 128 | [128-mock-interview](128-mock-interview/) | Python | Practice behavioural interviews with a live AI video interviewer. |
| 129 | [129-coding-challenges-coach](129-coding-challenges-coach/) | Python | AI coach that guides you through a coding challenge. |
| 130 | [130-sort-visualiser](130-sort-visualiser/) | JavaScript | Animates sorting algorithms step by step in the browser. |
| 131 | [131-code-review-agent](131-code-review-agent/) | Python | Reviews pull requests automatically and posts comments. |
| 133 | [133-particle-playground](133-particle-playground/) | JavaScript | Falling-sand simulation with fire, water and fireworks. |
| 134 | [134-agentic-engineering](134-agentic-engineering/) | Python | Runs an autonomous plan, code, test and review loop with crash recovery. |
| 135 | [135-voice-dictation](135-voice-dictation/) | Python | Speech-to-text dictation app with history. |
| 136 | [136-hyperfine](136-hyperfine/) | Go | Benchmarks shell commands with statistical analysis. |
| 137 | [137-fzf](137-fzf/) | Go | Interactive fuzzy finder for the terminal. |
| 138 | [138-dbm](138-dbm/) | Go | Key-value store using extendible hashing. |
| 139 | [139-code-context](139-code-context/) | Python | MCP server that gives AI agents searchable code context. |
| 140 | [140-bluetooth-proximity](140-bluetooth-proximity/) | Python | Warmer/colder finder for Bluetooth LE devices using signal strength. |
| 141 | [141-tail](141-tail/) | Go | Prints the last lines of files and follows them as they grow. |
| 142 | [142-software-kvm](142-software-kvm/) | Go | Shares one keyboard, mouse and clipboard across computers (Barrier-compatible). |
| 144 | [144-matrix-falling](144-matrix-falling/) | Go | Matrix-style falling characters in the terminal. |
| 145 | [145-disk-analyser](145-disk-analyser/) | Go | Scans a directory tree and draws it as a treemap to find space hogs. |
| 146 | [146-kanban](146-kanban/) | Go | Multi-user Kanban boards with labels, due dates, filters and team permissions. |
| 147 | [147-spaced-repetition](147-spaced-repetition/) | Go | Flashcard trainer with SM-2 scheduling, tags, stats and CSV/JSON import/export. |
| 148 | [148-developer-signal](148-developer-signal/) | TypeScript | Trigger.dev pipeline that collects HN, GitHub releases and RSS, groups stories, summarises them with Claude and ranks a daily digest. |
| 149 | [149-blake3](149-blake3/) | Go | From-scratch BLAKE3 hash with a b3sum-compatible CLI: keyed, derive-key, extended output, parallel hashing. |
| 150 | [150-websocket-server](150-websocket-server/) | Go | RFC 6455 WebSocket server from scratch: echo and chat modes, fragmentation, UTF-8 validation, close codes, keepalive, size limits. |
