#!/bin/sh
# xinetd を起動して TCP 接続を待ち受ける
exec xinetd -dontfork -stayalive
