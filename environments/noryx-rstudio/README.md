# Noryx RStudio environment

System workspace image aligned with the Onyxia RStudio image lineage:

```bash
docker build -t harbor.example.local/noryx-environments/noryx-rstudio:0.1.1 -f environments/noryx-rstudio/Dockerfile .
docker push harbor.example.local/noryx-environments/noryx-rstudio:0.1.1
```

Custom RStudio environments should inherit from this image:

```dockerfile
FROM harbor.example.local/noryx-environments/noryx-rstudio:0.1.1
RUN R -q -e 'install.packages("dplyr")'
```
