import subprocess,os,random,sys
from concurrent.futures import ThreadPoolExecutor
random.seed(4)
root=sys.argv[1]
A=[("Nordlys","Drift",2021,"Electronic"),("Nordlys","Polarnatt",2023,"Electronic"),("Mira Velten","Kupferlicht",2022,"Indie Pop"),("Mira Velten","Fernweh",2024,"Indie Pop"),("Hollow Pines","Timberline",2020,"Folk"),("The Paper Kites Club","Origami",2019,"Indie Rock"),("Saltwater Radio","Low Tide",2022,"Dream Pop"),("Kaja Brandt","Zwischen den Jahren",2023,"Singer-Songwriter")]
A+=[("Zora Lind","Hafenlicht",2021,"Indie Pop"),("Zora Lind","Sommerregen",2023,"Indie Pop"),("Zweitausend Meilen","Asphalt",2020,"Electronic"),("Zeitlos","Nachtzug",2024,"Electronic"),("Zinnober","Waldweg",2018,"Folk"),("Zirkel","Schleifen",2022,"Indie Rock")]
T=["Morgenrot","Glass Harbor","Slow Signal","Unter Strom","Lanterns","Fjordlicht"]
P=[("0E3B43","3DDBB0"),("1B1F3B","7C83FD"),("5A2A0C","FF7A45"),("3B1C32","E8A0BF"),("20331F","A7C957"),("2B2D42","EDF2F4"),("0B3954","BFD7EA"),("3D2C2E","FFD23F")]
jobs=[]
for i,(ar,al,y,g) in enumerate(A):
    d=f"{root}/{ar}/{al} ({y})"; os.makedirs(d,exist_ok=True)
    b,f=P[i%len(P)]
    shape=["drawbox=x=0:y=300:w=600:h=300:c=0x%s:t=fill"%f,"geq=r='if(lt(hypot(X-300,Y-300),190),0x%s,0x%s)':g='if(lt(hypot(X-300,Y-300),190),0x%s,0x%s)':b='if(lt(hypot(X-300,Y-300),190),0x%s,0x%s)'"%(f[:2],b[:2],f[2:4],b[2:4],f[4:],b[4:]),"drawbox=x=120:y=120:w=160:h=360:c=0x%s:t=fill,drawbox=x=330:y=240:w=150:h=240:c=0x%s:t=fill"%(f,f)][i%3]
    subprocess.run(["ffmpeg","-v","error","-y","-f","lavfi","-i",f"color=0x{b}:s=600x600","-vf","format=gbrp,"+shape,"-frames:v","1",d+"/cover.jpg"],check=True)
    for n,t in enumerate(T,1):
        ext=["mp3","flac","m4a","ogg"][i%4]
        dur=random.randint(150,240) if n>1 else 40
        jobs.append(["ffmpeg","-v","error","-y","-f","lavfi","-i",f"sine=f={200+40*n+i*15}:d={dur}","-ac","1","-ar","44100"]+(["-c:a","libvorbis"] if ext=="ogg" else [])+["-metadata",f"title={t}","-metadata",f"artist={ar}","-metadata",f"album_artist={ar}","-metadata",f"album={al}","-metadata",f"track={n}","-metadata",f"date={y}","-metadata",f"genre={g}",f"{d}/{n:02d} {t}.{ext}"])
with ThreadPoolExecutor(2) as e: list(e.map(lambda c:subprocess.run(c,check=True),jobs))

for i,ar in enumerate(sorted({a[0] for a in A})):
    if i%2: continue
    subprocess.run(["ffmpeg","-v","error","-y","-f","lavfi","-i","gradients=s=600x600:c0=0x%s:c1=0x%s:seed=%d"%(*P[i%len(P)],i),"-frames:v","1",f"{root}/{ar}/folder.jpg"],check=True)
