# up.sh NAME WHO "in1|in2|.." : queue inputs behind a slow turn, press Up (twice)
n=$1; w=$2; IFS='|' read -ra Q <<<"$3"
./t.sh $n $w $PWD/s-slow.json '{}' --model claude-opus-5-5; for i in $(seq 40); do ./k.sh $n $w cap | grep -q 'mode on\|for shortcuts\|manual\|default' && break; sleep 1; done; sleep 2
./k.sh $n $w "=slow" +1 Enter +3; for q in "${Q[@]}"; do ./k.sh $n $w "=$q" +1 Enter +2; done
c(){ ./k.sh $n $w cap | sed '1,/slow$/d' | grep -v 'effort$'; }
echo "#### $3"; c; ./k.sh $n $w Up +4; echo "-- Up"; c;  ./k.sh $n $w Up +4; echo "-- Up Up"; c; ./k.sh $n $w end
