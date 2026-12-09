#!/bin/sh
# pi-cpu.sh SECONDS: run on the Pi. CPU (% of the one core) and memory of
# ocellus, tintype and mediamtx, and how busy the whole system was, over
# SECONDS (default 30), read from /proc. The README benchmarks use it:
#   ssh root@pi sh -s 30 < tools/pi-cpu.sh
S=${1:-30}; HZ=$(getconf CLK_TCK)
procs="ocellus tintype mediamtx"
snap() { for p in $procs; do pid=$(pidof $p | cut -d' ' -f1); [ -n "$pid" ] && echo "$p $(awk '{print $14+$15}' /proc/$pid/stat)"; done; awk '/^cpu /{print "sys", $2+$3+$4+$7+$8, $5+$6}' /proc/stat; }
a=$(snap); sleep $S; b=$(snap)
for p in $procs; do
  t1=$(echo "$a" | awk -v p=$p '$1==p{print $2}'); t2=$(echo "$b" | awk -v p=$p '$1==p{print $2}')
  pid=$(pidof $p | cut -d' ' -f1)
  [ -n "$t1" ] && [ -n "$t2" ] && echo "$p cpu=$(echo "$t1 $t2 $S $HZ" | awk '{printf "%.1f", ($2-$1)*100/($3*$4)}')% rss=$(awk '/VmRSS/{print $2}' /proc/$pid/status)kB"
done
echo "$a" | awk '$1=="sys"{print $2, $3}' > /tmp/s1; echo "$b" | awk '$1=="sys"{print $2, $3}' > /tmp/s2
paste /tmp/s1 /tmp/s2 | awk '{busy=$3-$1; idle=$4-$2; printf "system busy=%.1f%%\n", busy*100/(busy+idle)}'
awk '/MemAvailable/{printf "mem available=%d MB\n", $2/1024}' /proc/meminfo
