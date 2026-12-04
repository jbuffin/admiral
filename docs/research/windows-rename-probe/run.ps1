$d = "$env:USERPROFILE\renameprobe"
Remove-Item "$d\done.txt","$d\out.txt" -ErrorAction SilentlyContinue
$a = New-ScheduledTaskAction -Execute "cmd.exe" -Argument "/c `"$d\renameprobe.exe $d\work > $d\out.txt 2>&1 & whoami /groups | findstr Mandatory >> $d\out.txt & echo done > $d\done.txt`""
$p = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType Interactive -RunLevel Limited
Register-ScheduledTask -TaskName renameprobe -Action $a -Principal $p -Force | Out-Null
Start-ScheduledTask -TaskName renameprobe
